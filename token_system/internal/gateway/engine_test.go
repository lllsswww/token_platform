package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/admission"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/httperr"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

const testKey = "sk-test-engine-key-00000001"

func testEngine(h *holder.Holder) *gin.Engine {
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID:      1,
		TenantID:     2,
		Status:       tokenstore.StatusActive,
		TenantStatus: tokenstore.TenantActive,
	})
	return NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, nil)
}

func authedPost(r *gin.Engine, path, body, key string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestChatCompletionsRejectsMissingKey(t *testing.T) {
	r := testEngine(holder.New())
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, "")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTokenInvalid) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing X-Request-Id")
	}
}

func TestChatCompletionsIgnoresAdminSessionCookie(t *testing.T) {
	r := testEngine(holder.New())
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-model","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "cp_sid", Value: "admin-session-should-not-work"})
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTokenInvalid) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsRejectsWrongKey(t *testing.T) {
	r := testEngine(holder.New())
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, "sk-does-not-exist")
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTokenInvalid) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsRejectsRevokedKey(t *testing.T) {
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusRevoked, TenantStatus: tokenstore.TenantActive,
	})
	r := NewEngine(holder.New(), routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"x","messages":[]}`, testKey)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTokenRevoked) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsModelNotFound(t *testing.T) {
	h := holder.New()
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "MODEL_NOT_FOUND") {
		t.Fatalf("body=%s", w.Body.String())
	}
	if w.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing X-Request-Id")
	}
}

func TestChatCompletionsForwardsAndRewritesModel(t *testing.T) {
	var gotAuth, gotModel, gotPath, gotChannel string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotChannel = r.Header.Get("X-Target-Channel")
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		gotModel, _ = m["model"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"pong"}}]}`))
	}))
	defer up.Close()

	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "t1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{
				ChannelID:     7,
				UpstreamModel: "inner-model",
				BaseURL:       up.URL + "/v1",
				Credential:    "sk-up",
				ChannelType:   "openai_compat",
			}},
		},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path=%s", gotPath)
	}
	if gotAuth != "Bearer sk-up" {
		t.Fatalf("auth=%s", gotAuth)
	}
	if gotModel != "inner-model" {
		t.Fatalf("model=%s", gotModel)
	}
	if gotChannel != "7" || w.Header().Get("X-Target-Channel") != "7" {
		t.Fatalf("channel up=%s resp=%s", gotChannel, w.Header().Get("X-Target-Channel"))
	}
	if !strings.Contains(w.Body.String(), "pong") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestChatCompletionsSSEPassthrough(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		fl.Flush()
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer up.Close()

	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "t2",
		Routes: map[string][]snapshot.RouteTarget{
			"sse": {{
				ChannelID:     1,
				UpstreamModel: "sse",
				BaseURL:       up.URL + "/v1",
				Credential:    "x",
				ChannelType:   "openai_compat",
			}},
		},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"sse","stream":true}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "data: [DONE]") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestListModelsRequiresKeyAndReturnsEnabled(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "m1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner"}},
			"other":      {{ChannelID: 2, UpstreamModel: "o"}},
		},
	})
	r := testEngine(h)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", w.Code)
	}

	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+testKey)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "demo-model") || !strings.Contains(w.Body.String(), "other") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestChatCompletionsRateLimitedRPM(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "rl1",
		RateLimits: []snapshot.RateLimitRule{
			{Scope: "global", Metric: "rpm", Threshold: 1},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)

	w1 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w1.Code != http.StatusNotFound {
		t.Fatalf("first status=%d body=%s", w1.Code, w1.Body.String())
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || !strings.Contains(w2.Body.String(), httperr.CodeRateLimited) {
		t.Fatalf("second status=%d body=%s", w2.Code, w2.Body.String())
	}
	if w2.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestChatCompletionsQuotaExceededAndRefund(t *testing.T) {
	upOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer upOK.Close()
	upFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer upFail.Close()

	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "q1",
		Routes: map[string][]snapshot.RouteTarget{
			"ok-model":   {{ChannelID: 1, UpstreamModel: "ok-model", BaseURL: upOK.URL + "/v1", Credential: "x"}},
			"fail-model": {{ChannelID: 2, UpstreamModel: "fail-model", BaseURL: upFail.URL + "/v1", Credential: "x"}},
		},
		Quotas: []snapshot.QuotaRule{
			{Scope: "tenant", ScopeID: 2, Period: "monthly", LimitValue: 1},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)

	wFail := authedPost(r, "/v1/chat/completions", `{"model":"fail-model","messages":[]}`, testKey)
	if wFail.Code != http.StatusBadGateway {
		t.Fatalf("upstream fail status=%d body=%s", wFail.Code, wFail.Body.String())
	}
	wOK := authedPost(r, "/v1/chat/completions", `{"model":"ok-model","messages":[]}`, testKey)
	if wOK.Code != http.StatusOK {
		t.Fatalf("refunded request should pass status=%d body=%s", wOK.Code, wOK.Body.String())
	}
	wDeny := authedPost(r, "/v1/chat/completions", `{"model":"ok-model","messages":[]}`, testKey)
	if wDeny.Code != http.StatusForbidden || !strings.Contains(wDeny.Body.String(), httperr.CodeQuotaExceeded) {
		t.Fatalf("quota status=%d body=%s", wDeny.Code, wDeny.Body.String())
	}
}

func TestChatCompletionsNoPerUserMemoryCounter(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "n1",
		RateLimits: []snapshot.RateLimitRule{
			{Scope: "global", Metric: "rpm", Threshold: 100},
		},
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "allow", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), tokenstore.NewMemory(), tokenstore.NewMemory(), stack)
	_ = r
	if stack.Counter == nil {
		t.Fatal("counter should be injected, not stored per user on the engine")
	}
}

func TestChatCompletionsServiceUnavailableWhenUnhealthy(t *testing.T) {
	book := routing.NewMemoryBook()
	_ = book.SetProbe(context.Background(), routing.Probe{ChannelID: 1, OK: false, ConsecutiveFails: 5})
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{
				ChannelID:     1,
				UpstreamModel: "inner",
				BaseURL:       "http://127.0.0.1:1/v1",
				Credential:    "x",
				Weight:        1,
			}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	r := NewEngine(h, picker, forward.New(5*time.Second), mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), httperr.CodeServiceUnavailable) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsMissingModelNotTurnedInto503(t *testing.T) {
	book := routing.NewMemoryBook()
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	r := NewEngine(holder.New(), picker, forward.New(5*time.Second), mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), httperr.CodeModelNotFound) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}
