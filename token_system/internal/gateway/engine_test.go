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

func TestUsageNotRecordedOnUpstreamFailure(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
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
	if emitter.Len() != 0 {
		t.Fatalf("failure must not record usage, got %d", emitter.Len())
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
	w := authedPost(r, "/v1/chat/completions", `{"model":"sse","stream":true}`, testKey)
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
