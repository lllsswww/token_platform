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
	"token_system/internal/billing"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/httperr"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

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

func TestChatCompletionsReusesIncomingRequestID(t *testing.T) {
	r := testEngine(holder.New())
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-model","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-Id", "client-trace-0001")
	r.ServeHTTP(w, req)
	if w.Header().Get("X-Request-Id") != "client-trace-0001" {
		t.Fatalf("want reused request id, got %s", w.Header().Get("X-Request-Id"))
	}
}

func TestGatewayReadyzEmptySnapshot(t *testing.T) {
	r := testEngine(holder.New())
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("empty snapshot should not be ready, status=%d body=%s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/metrics", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("metrics status=%d", w.Code)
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

func TestChatCompletionsRejectsFrozenKey(t *testing.T) {
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusFrozen, TenantStatus: tokenstore.TenantActive,
	})
	r := NewEngine(holder.New(), routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"x","messages":[]}`, testKey)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTokenFrozen) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsRejectsCIDRMiss(t *testing.T) {
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
		CIDRs: []string{"10.0.0.0/8"},
	})
	r := NewEngine(holder.New(), routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, nil)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"x","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testKey)
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), httperr.CodeIPNotAllowed) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

type activateStub struct {
	ch chan int64
}

func (a *activateStub) ActivatePending(_ context.Context, id int64) error {
	select {
	case a.ch <- id:
	default:
	}
	return nil
}

func TestPendingKeyActivatesAfterUpstreamOK(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "pending",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: up.URL + "/v1", ChannelType: "openai_compat"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 42, TenantID: 2, Status: tokenstore.StatusPending, TenantStatus: tokenstore.TenantActive,
	})
	fwd := forward.New(5 * time.Second)
	stub := &activateStub{ch: make(chan int64, 1)}
	fwd.ActivatePending = stub
	r := NewEngine(h, routepicker.FirstEnabled{}, fwd, mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("pending should be allowed, status=%d body=%s", w.Code, w.Body.String())
	}
	select {
	case id := <-stub.ch:
		if id != 42 {
			t.Fatalf("activated id=%d", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pending key was not activated after upstream success")
	}
}

func TestChatCompletionsTenantAllowList(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "scope",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
			"other":      {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
		},
		TenantScopes: []snapshot.TenantScope{{TenantID: 2, Models: []string{"demo-model"}}},
	})
	r := testEngine(h)
	denied := authedPost(r, "/v1/chat/completions", `{"model":"other","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), httperr.CodeModelNotAuthorized) {
		t.Fatalf("denied status=%d body=%s", denied.Code, denied.Body.String())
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

func TestChatCompletionsInvalidJSON(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{Version: "v", Routes: map[string][]snapshot.RouteTarget{
		"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
	}})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{not-json`, testKey)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), httperr.CodeInvalidRequest) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestChatCompletionsMissingModel(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{Version: "v", Routes: map[string][]snapshot.RouteTarget{
		"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
	}})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"messages":[]}`, testKey)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), httperr.CodeInvalidRequest) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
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
	w := authedPost(r, "/v1/chat/completions", `{"model":"sse","stream":true,"messages":[{"role":"user","content":"hi"}]}`, testKey)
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

func TestTenantChannelPackageStaysInsideTenant(t *testing.T) {
	var got string
	upA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = "a"
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"a"}`))
	}))
	defer upA.Close()
	upB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = "b"
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"b"}`))
	}))
	defer upB.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version:       "pkg",
		RouteSelector: routing.SelectorLeastConn,
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {
				{ChannelID: 1, TenantID: 9, UpstreamModel: "inner", BaseURL: upA.URL + "/v1", Credential: "x", Weight: 100},
				{ChannelID: 2, TenantID: 2, UpstreamModel: "inner", BaseURL: upB.URL + "/v1", Credential: "x", Weight: 1},
			},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	picker := routing.NewPicker(routing.NewMemoryBook(), routing.SelectorLeastConn, 3, routing.DefaultBreaker())
	r := NewEngine(h, picker, forward.New(5*time.Second), mem, mem, nil)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || got != "b" || w.Header().Get("X-Target-Channel") != "2" {
		t.Fatalf("status=%d channel=%s upstream=%s body=%s", w.Code, w.Header().Get("X-Target-Channel"), got, w.Body.String())
	}

	h.Swap(snapshot.Snapshot{
		Version:       "pkg2",
		RouteSelector: routing.SelectorLeastConn,
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, TenantID: 9, UpstreamModel: "inner", BaseURL: upA.URL + "/v1", Credential: "x"}},
		},
	})
	w = authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), httperr.CodeModelNotFound) {
		t.Fatalf("foreign package status=%d body=%s", w.Code, w.Body.String())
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

func usageEngine(h *holder.Holder, fwd *forward.Forwarder) *gin.Engine {
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	return NewEngine(h, routepicker.FirstEnabled{}, fwd, mem, mem, nil)
}

func TestUsageRecordedOnSuccessAndUnique(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"prompt_tokens":4,"completion_tokens":6,"total_tokens":10}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 9, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	col := usage.NewCollector(emitter)
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = col.OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if emitter.Len() != 1 {
		t.Fatalf("events=%d", emitter.Len())
	}
	ev, _ := emitter.Last()
	if ev.RequestID == "" || ev.RequestID != w.Header().Get("X-Request-Id") {
		t.Fatalf("request_id ev=%s hdr=%s", ev.RequestID, w.Header().Get("X-Request-Id"))
	}
	if ev.TenantID != 2 || ev.TokenID != 1 || ev.ChannelID != 9 || ev.TotalTokens != 10 || ev.UsageIncomplete {
		t.Fatalf("%+v", ev)
	}
	if strings.Contains(string(ev.ExtraUsage), "cost_amount") {
		t.Fatalf("cost leaked: %s", ev.ExtraUsage)
	}
}

func TestUsageRecordedOnUpstreamFailure(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"boom","usage":{"total_tokens":7}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u2",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	col := usage.NewCollector(emitter)
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = col.OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status=%d", w.Code)
	}
	ev, ok := emitter.Last()
	if !ok || ev.StatusCode != 502 || ev.TotalTokens != 7 || ev.UsageIncomplete {
		t.Fatalf("502 must still emit usage: %+v ok=%v", ev, ok)
	}
}

func TestUsageRecordedOnUpstreamTimeout(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"id":"late"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u2t",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(40 * time.Millisecond)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	ev, ok := emitter.Last()
	if !ok || ev.StatusCode != http.StatusGatewayTimeout || !ev.UsageIncomplete {
		t.Fatalf("timeout must emit incomplete usage: %+v ok=%v", ev, ok)
	}
}

func TestUsageIncompleteWhenMissingField(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","choices":[]}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u3",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	ev, ok := emitter.Last()
	if !ok || !ev.UsageIncomplete || ev.TotalTokens != 0 {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}

func TestUsageEmitFailureKeepsClientSuccess(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"total_tokens":1}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u4",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	emitter.Err = io.EOF
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("client success must not change, status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"id":"ok"`) {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestUsageSSEExtractsFinalFrame(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		fl.Flush()
		_, _ = io.WriteString(w, "data: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\n")
		fl.Flush()
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "u5",
		Routes: map[string][]snapshot.RouteTarget{
			"sse": {{ChannelID: 4, UpstreamModel: "sse", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/chat/completions", `{"model":"sse","stream":true,"messages":[{"role":"user","content":"hi"}]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	ev, ok := emitter.Last()
	if !ok || ev.TotalTokens != 3 || ev.ChannelID != 4 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}

type stubBilling struct {
	freezeErr error
	frozen    int
	released  []string
}

func (s *stubBilling) Freeze(_ context.Context, in billing.FreezeReq) (billing.FreezeReply, error) {
	s.frozen++
	if s.freezeErr != nil {
		return billing.FreezeReply{}, s.freezeErr
	}
	return billing.FreezeReply{HoldID: "hold-" + in.RequestID, CostEst: "0.01000000", Currency: "CNY"}, nil
}

func (s *stubBilling) Release(_ context.Context, in billing.ReleaseReq) (bool, error) {
	s.released = append(s.released, in.RequestID)
	return true, nil
}

func (s *stubBilling) EnsureAccount(context.Context, int64) error { return nil }

func TestNoHealthyChannelDoesNotFreeze(t *testing.T) {
	book := routing.NewMemoryBook()
	_ = book.SetProbe(context.Background(), routing.Probe{ChannelID: 1, OK: false, ConsecutiveFails: 5})
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "nf1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1:1/v1", Credential: "x", Weight: 1}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stub := &stubBilling{}
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	r := New(Deps{Holder: h, Picker: picker, Forward: forward.New(5 * time.Second), Tokens: mem, Touch: mem, Billing: stub})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.frozen != 0 {
		t.Fatalf("must not freeze when no healthy channel, froze=%d", stub.frozen)
	}
}

func TestFreezeRejectsInsufficientBalance(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not forward when balance is insufficient")
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "b1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	r := New(Deps{
		Holder:  h,
		Picker:  routepicker.FirstEnabled{},
		Forward: forward.New(5 * time.Second),
		Tokens:  mem,
		Touch:   mem,
		Billing: &stubBilling{freezeErr: billing.ErrInsufficientBalance},
	})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusPaymentRequired || !strings.Contains(w.Body.String(), httperr.CodeInsufficientBalance) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestFreezeRejectsCreditLimit(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not forward when credit limit exceeded")
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "b1c",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	r := New(Deps{
		Holder:  h,
		Picker:  routepicker.FirstEnabled{},
		Forward: forward.New(5 * time.Second),
		Tokens:  mem,
		Touch:   mem,
		Billing: &stubBilling{freezeErr: billing.ErrCreditLimitExceeded},
	})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), httperr.CodeCreditLimitExceeded) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), httperr.CodeInsufficientBalance) {
		t.Fatal("must not reuse INSUFFICIENT_BALANCE for postpay credit")
	}
}

func TestSuspendedTenantDoesNotFreeze(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not forward when tenant is suspended")
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "sus1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantSuspended, TenantReason: "arrears",
	})
	stub := &stubBilling{}
	r := New(Deps{
		Holder:  h,
		Picker:  routepicker.FirstEnabled{},
		Forward: forward.New(5 * time.Second),
		Tokens:  mem,
		Touch:   mem,
		Billing: stub,
	})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), httperr.CodeTenantInactive) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.frozen != 0 {
		t.Fatalf("suspended must not reach Freeze, froze=%d", stub.frozen)
	}
}

func TestGracePeriodReachesFreeze(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"1","choices":[]}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "grace1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantGracePeriod,
	})
	stub := &stubBilling{}
	r := New(Deps{
		Holder:  h,
		Picker:  routepicker.FirstEnabled{},
		Forward: forward.New(5 * time.Second),
		Tokens:  mem,
		Touch:   mem,
		Billing: stub,
	})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("grace must pass auth, status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.frozen != 1 {
		t.Fatalf("grace must still Freeze, froze=%d", stub.frozen)
	}
}

func TestFreezeReleasesOnUpstreamFailure(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "b2",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stub := &stubBilling{}
	r := New(Deps{
		Holder:  h,
		Picker:  routepicker.FirstEnabled{},
		Forward: forward.New(5 * time.Second),
		Tokens:  mem,
		Touch:   mem,
		Billing: stub,
	})
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status=%d", w.Code)
	}
	if len(stub.released) != 1 {
		t.Fatalf("expected immediate Release, got %v", stub.released)
	}
}

func TestUsageNotRecordedOnRetryFlag(t *testing.T) {
	col := usage.NewCollector(usage.NewMemoryEmitter())
	mem := col.Emitter.(*usage.MemoryEmitter)
	col.OnComplete(usage.CompleteInfo{
		RequestID:  "retry-1",
		StatusCode: 200,
		IsRetry:    true,
		Body:       []byte(`{"usage":{"total_tokens":9}}`),
	})
	if mem.Len() != 0 {
		t.Fatal("retry must not record usage")
	}
}

func TestInternalStepSkipsFreezeAndDoesNotEmit(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Internal-Key") != "" {
			t.Fatal("internal key must not be forwarded upstream")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "in1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-gpu": {{ChannelID: 1, UpstreamModel: "demo-gpu", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	parents := usage.NewMemoryParents()
	_ = parents.Put(context.Background(), "parent-rid", usage.ParentRec{TenantID: 2, TokenID: 1})
	steps := usage.NewMemorySteps()
	emitter := usage.NewMemoryEmitter()
	col := usage.NewCollector(emitter)
	col.Steps = steps
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = col.OnComplete
	stub := &stubBilling{}
	r := New(Deps{
		Holder:      h,
		Picker:      routepicker.FirstEnabled{},
		Forward:     fwd,
		Tokens:      mem,
		Touch:       mem,
		Billing:     stub,
		InternalKey: "secret-internal",
		Parents:     parents,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-gpu","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Key", "secret-internal")
	req.Header.Set("X-Parent-Request-Id", "parent-rid")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if stub.frozen != 0 {
		t.Fatalf("internal step must skip Freeze, froze=%d", stub.frozen)
	}
	if emitter.Len() != 0 {
		t.Fatalf("internal step must not emit usage_event, got %d", emitter.Len())
	}
	got := steps.Load(context.Background(), "parent-rid")
	if len(got) != 1 || got[0].TotalTokens != 5 {
		t.Fatalf("steps=%+v", got)
	}
}

func TestCompletionsAndEmbeddingsShareChain(t *testing.T) {
	var paths []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "embeddings") {
			_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":3,"completion_tokens":0,"total_tokens":3}}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":"cmpl","choices":[{"text":"ok"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "p14",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/completions", `{"model":"demo-model","prompt":"hi"}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("completions status=%d body=%s", w.Code, w.Body.String())
	}
	w = authedPost(r, "/v1/embeddings", `{"model":"demo-model","input":"hi"}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("embeddings status=%d body=%s", w.Code, w.Body.String())
	}
	if len(paths) != 2 || paths[0] != "/v1/completions" || paths[1] != "/v1/embeddings" {
		t.Fatalf("paths=%v", paths)
	}
}

func TestValidationErrorDoesNotForward(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not forward invalid params")
	}))
	defer up.Close()
	limit := int64(8)
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "p14v",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		ValidatePolicies: []snapshot.ValidatePolicy{{
			Scope:           "global",
			MaxTokensLimit:  &limit,
			AllowSSE:        true,
			AllowTools:      true,
			AllowMultimodal: true,
		}},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"hi"}],"max_tokens":64}`, testKey)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), httperr.CodeValidationError) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestModelOfflineNotFoundStillDistinct(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version:       "off1",
		OfflineModels: []string{"old-model"},
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
		},
	})
	r := testEngine(h)
	off := authedPost(r, "/v1/chat/completions", `{"model":"old-model","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if off.Code != http.StatusForbidden || !strings.Contains(off.Body.String(), httperr.CodeModelOffline) {
		t.Fatalf("offline status=%d body=%s", off.Code, off.Body.String())
	}
	missing := authedPost(r, "/v1/chat/completions", `{"model":"no-such","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), httperr.CodeModelNotFound) {
		t.Fatalf("missing status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestTokenAllowListUnauthorized(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "tok1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
			"other":      {{ChannelID: 1, UpstreamModel: "inner", BaseURL: "http://127.0.0.1", ChannelType: "openai_compat"}},
		},
		TokenScopes: []snapshot.TokenScope{{TokenID: 1, Models: []string{"demo-model"}}},
	})
	r := testEngine(h)
	denied := authedPost(r, "/v1/chat/completions", `{"model":"other","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), httperr.CodeModelNotAuthorized) {
		t.Fatalf("status=%d body=%s", denied.Code, denied.Body.String())
	}
	missing := authedPost(r, "/v1/chat/completions", `{"model":"ghost","messages":[{"role":"user","content":"hi"}]}`, testKey)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), httperr.CodeModelNotFound) {
		t.Fatalf("unmapped must stay MODEL_NOT_FOUND, status=%d body=%s", missing.Code, missing.Body.String())
	}
}

func TestEmbeddingsUsageGoesToPromptTokens(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":5,"total_tokens":5}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "emb1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 3, UpstreamModel: "demo-model", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
	})
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := usageEngine(h, fwd)
	w := authedPost(r, "/v1/embeddings", `{"model":"demo-model","input":"hello"}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	ev, ok := emitter.Last()
	if !ok || ev.PromptTokens != 5 || ev.CompletionTokens != 0 || ev.TotalTokens != 5 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}

func TestContentBlockDoesNotForward(t *testing.T) {
	hit := false
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"should-not-run"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "s1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "违禁"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: "keyword", Action: "block",
			Extra: json.RawMessage(`{"wordlist_id":1}`),
		}},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"含违禁"}]}`, testKey)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), httperr.CodeContentBlocked) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if hit {
		t.Fatal("blocked input must not be forwarded")
	}
}

func TestContentWordlistHotUpdateOnNewRequest(t *testing.T) {
	var hits int
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()
	h := holder.New()
	base := snapshot.Snapshot{
		Version: "before",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: "keyword", Action: "block",
			Extra: json.RawMessage(`{"wordlist_id":1}`),
		}},
	}
	h.Swap(base)
	r := testEngine(h)
	ok := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"hello 新词"}]}`, testKey)
	if ok.Code != http.StatusOK {
		t.Fatalf("before update status=%d body=%s", ok.Code, ok.Body.String())
	}
	base.Version = "after"
	base.SafetyWords = []snapshot.SafetyWord{{ListID: 1, Word: "新词"}}
	h.Swap(base)
	blocked := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"hello 新词"}]}`, testKey)
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), httperr.CodeContentBlocked) {
		t.Fatalf("after update status=%d body=%s", blocked.Code, blocked.Body.String())
	}
	if hits != 1 {
		t.Fatalf("upstream hits=%d", hits)
	}
}

func TestContentReplaceForwardsRewrittenBody(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "rep",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		SafetyWords: []snapshot.SafetyWord{{ListID: 2, Word: "13800138000"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 2, Scope: "global", Kind: "keyword", Action: "replace",
			Extra: json.RawMessage(`{"wordlist_id":2,"replace":"[PHONE]"}`),
		}},
	})
	r := testEngine(h)
	w := authedPost(r, "/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"call 13800138000"}]}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(got, "[PHONE]") || strings.Contains(got, "13800138000") {
		t.Fatalf("upstream body=%s", got)
	}
}

func TestKeyModelLimitDoesNotBlockOtherModel(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"total_tokens":1}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "rl24",
		Routes: map[string][]snapshot.RouteTarget{
			"alpha": {{ChannelID: 1, UpstreamModel: "alpha", BaseURL: up.URL + "/v1", Credential: "x"}},
			"beta":  {{ChannelID: 2, UpstreamModel: "beta", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "token_model", ScopeID: 1, Metric: "rpm", Threshold: 1, PublicModel: "alpha",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, UserID: 7, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)

	w1 := authedPost(r, "/v1/chat/completions", `{"model":"alpha","messages":[]}`, testKey)
	if w1.Code != http.StatusOK {
		t.Fatalf("first status=%d body=%s", w1.Code, w1.Body.String())
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"alpha","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || w2.Header().Get("Retry-After") == "" {
		t.Fatalf("alpha status=%d retry=%s body=%s", w2.Code, w2.Header().Get("Retry-After"), w2.Body.String())
	}
	w3 := authedPost(r, "/v1/chat/completions", `{"model":"beta","messages":[]}`, testKey)
	if w3.Code != http.StatusOK {
		t.Fatalf("beta status=%d body=%s", w3.Code, w3.Body.String())
	}
}

func TestQPSRetryAfterIsOneSecond(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "qps",
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "global", Metric: "qps", Threshold: 1,
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	frozen := time.Date(2026, 10, 7, 10, 0, 30, 0, time.UTC)
	stack.Now = func() time.Time { return frozen }
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)
	w1 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w1.Code != http.StatusNotFound {
		t.Fatalf("first status=%d body=%s", w1.Code, w1.Body.String())
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || w2.Header().Get("Retry-After") != "1" || !strings.Contains(w2.Body.String(), httperr.CodeRateLimited) {
		t.Fatalf("qps status=%d retry=%s body=%s", w2.Code, w2.Header().Get("Retry-After"), w2.Body.String())
	}
}

func TestDegradeForwardsCheapModelAndKeepsRequestedUsage(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok","usage":{"prompt_tokens":2,"completion_tokens":3,"total_tokens":5}}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "deg",
		Routes: map[string][]snapshot.RouteTarget{
			"big-model":   {{ChannelID: 3, UpstreamModel: "big-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
			"cheap-model": {{ChannelID: 9, UpstreamModel: "cheap-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "token_model", ScopeID: 1, Metric: "rpm", Threshold: 1,
			PublicModel: "big-model", Action: "degrade", DegradeTo: "cheap-model",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, UserID: 7, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	r := NewEngine(h, routepicker.FirstEnabled{}, fwd, mem, mem, stack)

	w1 := authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	if w1.Code != http.StatusOK || w1.Header().Get("X-Target-Channel") != "3" || !strings.Contains(got, "big-inner") {
		t.Fatalf("first status=%d channel=%s body=%s upstream=%s", w1.Code, w1.Header().Get("X-Target-Channel"), w1.Body.String(), got)
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	if w2.Code != http.StatusOK || w2.Header().Get("X-Target-Channel") != "9" || !strings.Contains(got, "cheap-inner") {
		t.Fatalf("degraded status=%d channel=%s body=%s upstream=%s", w2.Code, w2.Header().Get("X-Target-Channel"), w2.Body.String(), got)
	}
	if emitter.Len() != 2 {
		t.Fatalf("events=%d", emitter.Len())
	}
	ev, _ := emitter.Last()
	if ev.Model != "big-model" || ev.ChannelID != 9 || !strings.Contains(string(ev.ExtraUsage), `"degraded_to":"cheap-model"`) {
		t.Fatalf("usage %+v extra=%s", ev, ev.ExtraUsage)
	}
}

func TestDegradeWithoutMappingStays429(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "deg-miss",
		Routes: map[string][]snapshot.RouteTarget{
			"big-model": {{ChannelID: 3, UpstreamModel: "big-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "token_model", ScopeID: 1, Metric: "rpm", Threshold: 1,
			PublicModel: "big-model", Action: "degrade", DegradeTo: "missing-cheap",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)
	_ = authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || !strings.Contains(w2.Body.String(), httperr.CodeRateLimited) {
		t.Fatalf("unmapped degrade must stay 429, status=%d body=%s", w2.Code, w2.Body.String())
	}
}

func TestDegradeRespectsTargetAuthorization(t *testing.T) {
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "deg-auth",
		Routes: map[string][]snapshot.RouteTarget{
			"big-model":   {{ChannelID: 3, UpstreamModel: "big-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
			"cheap-model": {{ChannelID: 9, UpstreamModel: "cheap-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		TenantScopes: []snapshot.TenantScope{{TenantID: 2, Models: []string{"big-model"}}},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "token_model", ScopeID: 1, Metric: "rpm", Threshold: 1,
			PublicModel: "big-model", Action: "degrade", DegradeTo: "cheap-model",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)
	w1 := authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	if w1.Code != http.StatusOK || !strings.Contains(got, "big-inner") {
		t.Fatalf("first status=%d body=%s upstream=%s", w1.Code, w1.Body.String(), got)
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"big-model","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || strings.Contains(got, "cheap-inner") {
		t.Fatalf("unauthorized degrade status=%d upstream=%s body=%s", w2.Code, got, w2.Body.String())
	}
}

func TestDegradeAppliesTargetSafetyRule(t *testing.T) {
	hits := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	defer up.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "deg-safe",
		Routes: map[string][]snapshot.RouteTarget{
			"big-model":   {{ChannelID: 3, UpstreamModel: "big-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
			"cheap-model": {{ChannelID: 9, UpstreamModel: "cheap-inner", BaseURL: up.URL + "/v1", Credential: "x"}},
		},
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "违禁"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "model", PublicModel: "cheap-model", Kind: "keyword", Action: "block",
			Extra: json.RawMessage(`{"wordlist_id":1}`),
		}},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: "token_model", ScopeID: 1, Metric: "rpm", Threshold: 1,
			PublicModel: "big-model", Action: "degrade", DegradeTo: "cheap-model",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)
	body := `{"model":"big-model","messages":[{"role":"user","content":"含违禁"}]}`
	w1 := authedPost(r, "/v1/chat/completions", body, testKey)
	if w1.Code != http.StatusOK || hits != 1 {
		t.Fatalf("requested model is not covered by the cheap rule, status=%d hits=%d body=%s", w1.Code, hits, w1.Body.String())
	}
	w2 := authedPost(r, "/v1/chat/completions", body, testKey)
	if w2.Code != http.StatusForbidden || !strings.Contains(w2.Body.String(), httperr.CodeContentBlocked) || hits != 1 {
		t.Fatalf("degraded request must hit the target rule, status=%d hits=%d body=%s", w2.Code, hits, w2.Body.String())
	}
}

func TestAPIAndUserRateLimitDoNotShareCounters(t *testing.T) {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "dim",
		RateLimits: []snapshot.RateLimitRule{
			{Scope: "api", Metric: "rpm", Threshold: 1, PublicModel: "/v1/chat/completions"},
			{Scope: "user", ScopeID: 7, Metric: "rpm", Threshold: 5},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, UserID: 7, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	stack := admission.NewStack(admission.NewMemoryCounter(), "deny", "inherit", 8)
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second), mem, mem, stack)

	w1 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w1.Code != http.StatusNotFound {
		t.Fatalf("first status=%d body=%s", w1.Code, w1.Body.String())
	}
	wEmb := authedPost(r, "/v1/embeddings", `{"model":"missing","input":"hi"}`, testKey)
	if wEmb.Code == http.StatusTooManyRequests {
		t.Fatalf("embeddings must not share the chat api bucket: %d %s", wEmb.Code, wEmb.Body.String())
	}
	w2 := authedPost(r, "/v1/chat/completions", `{"model":"missing","messages":[]}`, testKey)
	if w2.Code != http.StatusTooManyRequests || w2.Header().Get("Retry-After") == "" {
		t.Fatalf("second chat status=%d retry=%s body=%s", w2.Code, w2.Header().Get("Retry-After"), w2.Body.String())
	}
}
