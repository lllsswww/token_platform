package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"token_system/internal/billing"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/respcache"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

const otherKey = "sk-test-engine-key-00000002"

type safeBill struct {
	mu        sync.Mutex
	freezeErr error
	frozen    int
	released  []string
}

func (s *safeBill) Freeze(_ context.Context, in billing.FreezeReq) (billing.FreezeReply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frozen++
	if s.freezeErr != nil {
		return billing.FreezeReply{}, s.freezeErr
	}
	return billing.FreezeReply{HoldID: "hold-" + in.RequestID, CostEst: "1.00000000", Currency: "CNY"}, nil
}

func (s *safeBill) Release(_ context.Context, in billing.ReleaseReq) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.released = append(s.released, in.RequestID)
	return true, nil
}

func (s *safeBill) EnsureAccount(context.Context, int64) error { return nil }

func (s *safeBill) frozenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.frozen
}

func (s *safeBill) releases() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.released))
	copy(out, s.released)
	return out
}

type cacheRig struct {
	engine  *gin.Engine
	kv      *respcache.Memory
	reg     *observe.Registry
	usage   *usage.MemoryEmitter
	bill    *safeBill
	forward *forward.Forwarder
}

func newCacheRig(t *testing.T, h *holder.Holder, mode string, picker routepicker.Picker) *cacheRig {
	t.Helper()
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	mem.Put(tokenhash.SumHex(otherKey), tokenstore.Record{
		TokenID: 8, TenantID: 3, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	kv := respcache.NewMemory()
	reg := observe.NewRegistry("cache")
	cache := respcache.New(kv, mode, time.Minute, 1, reg)
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(5 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	if picker == nil {
		picker = routepicker.FirstEnabled{}
	}
	bill := &safeBill{}
	engine := New(Deps{
		Holder: h, Picker: picker, Forward: fwd, Tokens: mem, Touch: mem,
		Billing: bill, Metrics: reg, ResponseCache: cache,
	})
	return &cacheRig{engine: engine, kv: kv, reg: reg, usage: emitter, bill: bill, forward: fwd}
}

func (r *cacheRig) post(path, body, key string) *httptest.ResponseRecorder {
	return authedPost(r.engine, path, body, key)
}

func cacheField(ev usage.Event) string {
	var wrap struct {
		ResponseCache string `json:"response_cache"`
	}
	_ = json.Unmarshal(ev.ExtraUsage, &wrap)
	return wrap.ResponseCache
}

func embedSnap(url string, routes ...snapshot.RouteTarget) *holder.Holder {
	if len(routes) == 0 {
		routes = []snapshot.RouteTarget{{ChannelID: 4, UpstreamModel: "inner", BaseURL: url + "/v1", Credential: "x", Weight: 1}}
	}
	h := holder.New()
	h.Swap(snapshot.Snapshot{Version: "cache", Routes: map[string][]snapshot.RouteTarget{"demo-model": routes}})
	return h
}

func TestResponseCacheOffDoesNotChangeForward(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":3,"completion_tokens":0,"total_tokens":3}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "off", nil)
	body := `{"model":"demo-model","input":"hello"}`
	for i := 0; i < 2; i++ {
		w := rig.post("/v1/embeddings", body, testKey)
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		if w.Header().Get("X-Response-Cache") != "" {
			t.Fatalf("off mode wrote %q", w.Header().Get("X-Response-Cache"))
		}
	}
	if calls.Load() != 2 || rig.kv.Gets() != 0 || rig.kv.Sets() != 0 {
		t.Fatalf("calls=%d gets=%d sets=%d", calls.Load(), rig.kv.Gets(), rig.kv.Sets())
	}
}

func TestResponseCacheHitBillsCustomerNotUpstream(t *testing.T) {
	var calls atomic.Int32
	const payload = `{"data":[{"embedding":[0.2]}],"usage":{"prompt_tokens":5,"completion_tokens":0,"total_tokens":5}}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	body := `{"model":"demo-model","input":"hello"}`
	first := rig.post("/v1/embeddings", body, testKey)
	if first.Code != http.StatusOK || first.Header().Get("X-Response-Cache") != "miss" {
		t.Fatalf("first status=%d cache=%q body=%s", first.Code, first.Header().Get("X-Response-Cache"), first.Body.String())
	}
	second := rig.post("/v1/embeddings", body, testKey)
	if second.Code != http.StatusOK || second.Header().Get("X-Response-Cache") != "hit" {
		t.Fatalf("second status=%d cache=%q body=%s", second.Code, second.Header().Get("X-Response-Cache"), second.Body.String())
	}
	if second.Body.String() != payload || calls.Load() != 1 {
		t.Fatalf("calls=%d body=%s", calls.Load(), second.Body.String())
	}
	if rig.usage.Len() != 2 {
		t.Fatalf("usage=%d", rig.usage.Len())
	}
	a, b := rig.usage.Events[0], rig.usage.Events[1]
	if a.RequestID == b.RequestID || a.PromptTokens != 5 || b.PromptTokens != 5 || b.CompletionTokens != 0 {
		t.Fatalf("a=%+v b=%+v", a, b)
	}
	if cacheField(a) != "" || cacheField(b) != "hit" {
		t.Fatalf("cache a=%q b=%q extra=%s", cacheField(a), cacheField(b), b.ExtraUsage)
	}
	if rig.bill.frozenCount() != 2 || len(rig.bill.releases()) != 0 {
		t.Fatalf("frozen=%d released=%v", rig.bill.frozenCount(), rig.bill.releases())
	}
	meta := rig.post("/v1/embeddings", `{"model":"demo-model","input":"hello","metadata":{"trace":"b"}}`, testKey)
	if meta.Header().Get("X-Response-Cache") != "hit" || calls.Load() != 1 {
		t.Fatalf("metadata cache=%q calls=%d", meta.Header().Get("X-Response-Cache"), calls.Load())
	}
	other := rig.post("/v1/embeddings", body, otherKey)
	if other.Header().Get("X-Response-Cache") != "miss" || calls.Load() != 2 {
		t.Fatalf("other tenant cache=%q calls=%d body=%s", other.Header().Get("X-Response-Cache"), calls.Load(), other.Body.String())
	}
}

func TestResponseCacheCoalesceOneUpstream(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	defer letGo()
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[1]}],"usage":{"prompt_tokens":4,"completion_tokens":0,"total_tokens":4}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	const n = 4
	body := `{"model":"demo-model","input":"same"}`
	recs := make([]*httptest.ResponseRecorder, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			recs[i] = rig.post("/v1/embeddings", body, testKey)
		}(i)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (calls.Load() != 1 || rig.forward.ResponseCacheWaiters() != n-1) {
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 1 || rig.forward.ResponseCacheWaiters() != n-1 {
		t.Fatalf("calls=%d waiters=%d", calls.Load(), rig.forward.ResponseCacheWaiters())
	}
	letGo()
	wg.Wait()
	if calls.Load() != 1 || rig.bill.frozenCount() != n || rig.usage.Len() != n {
		t.Fatalf("calls=%d frozen=%d usage=%d", calls.Load(), rig.bill.frozenCount(), rig.usage.Len())
	}
	leaders, coalesced := 0, 0
	ids := map[string]struct{}{}
	for _, ev := range rig.usage.Events {
		ids[ev.RequestID] = struct{}{}
		if ev.PromptTokens != 4 {
			t.Fatalf("tokens %+v", ev)
		}
		switch cacheField(ev) {
		case "":
			leaders++
		case "coalesce":
			coalesced++
		default:
			t.Fatalf("cache %q", cacheField(ev))
		}
	}
	if leaders != 1 || coalesced != n-1 || len(ids) != n {
		t.Fatalf("leaders=%d coalesce=%d ids=%d", leaders, coalesced, len(ids))
	}
	miss, share := 0, 0
	for _, w := range recs {
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		switch w.Header().Get("X-Response-Cache") {
		case "miss":
			miss++
		case "coalesce":
			share++
		default:
			t.Fatalf("header %q", w.Header().Get("X-Response-Cache"))
		}
	}
	if miss != 1 || share != n-1 {
		t.Fatalf("miss=%d coalesce=%d", miss, share)
	}
}

func TestResponseCacheSamplingDoesNotCollide(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ok","choices":[{"message":{"role":"assistant","content":"x"}}],"usage":{"prompt_tokens":2,"completion_tokens":1,"total_tokens":3}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	base := `{"model":"demo-model","temperature":0,"messages":[{"role":"user","content":"hi"}]}`
	withP := `{"model":"demo-model","temperature":0,"top_p":0.2,"messages":[{"role":"user","content":"hi"}]}`
	zero := `{"model":"demo-model","temperature":0.0,"messages":[{"role":"user","content":"hi"}]}`
	a := rig.post("/v1/chat/completions", base, testKey)
	b := rig.post("/v1/chat/completions", withP, testKey)
	c := rig.post("/v1/chat/completions", zero, testKey)
	if a.Header().Get("X-Response-Cache") != "miss" || b.Header().Get("X-Response-Cache") != "miss" || c.Header().Get("X-Response-Cache") != "hit" {
		t.Fatalf("a=%s b=%s c=%s calls=%d", a.Header().Get("X-Response-Cache"), b.Header().Get("X-Response-Cache"), c.Header().Get("X-Response-Cache"), calls.Load())
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}

func TestResponseCacheBypassSkipsRedis(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ok","choices":[{"message":{"content":"x"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	bodies := []string{
		`{"model":"demo-model","messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"demo-model","temperature":0.7,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"demo-model","temperature":0,"n":2,"messages":[{"role":"user","content":"hi"}]}`,
		`{"model":"demo-model","temperature":0,"tools":[{"type":"function"}],"messages":[{"role":"user","content":"hi"}]}`,
	}
	for _, body := range bodies {
		w := rig.post("/v1/chat/completions", body, testKey)
		if w.Code != http.StatusOK || w.Header().Get("X-Response-Cache") != "" {
			t.Fatalf("status=%d cache=%q body=%s", w.Code, w.Header().Get("X-Response-Cache"), body)
		}
	}
	if rig.kv.Gets() != 0 || rig.kv.Sets() != 0 || calls.Load() != int32(len(bodies)) {
		t.Fatalf("gets=%d sets=%d calls=%d", rig.kv.Gets(), rig.kv.Sets(), calls.Load())
	}
}

func TestResponseCacheWeightKeepsHitUntilUpstreamChanges(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[1]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer up.Close()
	h := holder.New()
	route := func(weight int, extra bool) {
		routes := []snapshot.RouteTarget{{ChannelID: 4, UpstreamModel: "inner", BaseURL: up.URL + "/v1", Weight: weight}}
		if extra {
			routes = append(routes, snapshot.RouteTarget{ChannelID: 5, UpstreamModel: "other", BaseURL: up.URL + "/v1", Weight: 1})
		}
		h.Swap(snapshot.Snapshot{Version: "w", Routes: map[string][]snapshot.RouteTarget{"demo-model": routes}})
	}
	route(1, false)
	rig := newCacheRig(t, h, "exact", nil)
	body := `{"model":"demo-model","input":"w"}`
	if rig.post("/v1/embeddings", body, testKey).Header().Get("X-Response-Cache") != "miss" {
		t.Fatal("first")
	}
	gets := rig.kv.Gets()
	route(9, false)
	if rig.post("/v1/embeddings", body, testKey).Header().Get("X-Response-Cache") != "hit" || calls.Load() != 1 {
		t.Fatalf("weight change calls=%d", calls.Load())
	}
	route(9, true)
	third := rig.post("/v1/embeddings", body, testKey)
	if third.Header().Get("X-Response-Cache") != "" || rig.kv.Gets() != gets+1 || calls.Load() != 2 {
		t.Fatalf("multi cache=%q gets=%d want %d calls=%d", third.Header().Get("X-Response-Cache"), rig.kv.Gets(), gets+1, calls.Load())
	}
}

func TestResponseCacheFreezeFailureDoesNotReplay(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[9]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	body := `{"model":"demo-model","input":"pay"}`
	if rig.post("/v1/embeddings", body, testKey).Code != http.StatusOK {
		t.Fatal("prime")
	}
	rig.bill.freezeErr = billing.ErrInsufficientBalance
	w := rig.post("/v1/embeddings", body, testKey)
	if w.Code != http.StatusPaymentRequired || strings.Contains(w.Body.String(), "embedding") || calls.Load() != 1 {
		t.Fatalf("status=%d calls=%d body=%s", w.Code, calls.Load(), w.Body.String())
	}
	if rig.kv.Len() != 1 {
		t.Fatal("freeze failure removed the entry")
	}
}

func TestResponseCacheFailureReleasesHold(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, `{"error":"no"}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	w := rig.post("/v1/embeddings", `{"model":"demo-model","input":"bad"}`, testKey)
	if w.Code != http.StatusBadGateway || len(rig.bill.releases()) != 1 || rig.kv.Sets() != 0 {
		t.Fatalf("status=%d released=%v sets=%d", w.Code, rig.bill.releases(), rig.kv.Sets())
	}
	if w.Header().Get("X-Response-Cache") != "miss" {
		t.Fatalf("cache=%q", w.Header().Get("X-Response-Cache"))
	}
}

func TestResponseCacheOutputBlockDeletesKey(t *testing.T) {
	const reply = `{"id":"ok","choices":[{"message":{"role":"assistant","content":"这里有违禁"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	defer up.Close()
	h := embedSnap(up.URL)
	rig := newCacheRig(t, h, "exact", nil)
	body := `{"model":"demo-model","temperature":0,"messages":[{"role":"user","content":"hi"}]}`
	if rig.post("/v1/chat/completions", body, testKey).Code != http.StatusOK {
		t.Fatal("prime")
	}
	snap := h.Get()
	snap.SafetyWords = []snapshot.SafetyWord{{ListID: 1, Word: "违禁"}}
	snap.SafetyRules = []snapshot.SafetyRule{{
		ID: 1, Scope: "global", Kind: "keyword", Action: "block", CheckOutput: true,
		Extra: json.RawMessage(`{"wordlist_id":1}`),
	}}
	snap.Version = "blocked"
	h.Swap(*snap)
	blocked := rig.post("/v1/chat/completions", body, testKey)
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), "OUTPUT_BLOCKED") && !strings.Contains(blocked.Body.String(), "blocked") {
		t.Fatalf("status=%d body=%s", blocked.Code, blocked.Body.String())
	}
	if rig.kv.Len() != 0 {
		t.Fatal("blocked hit left the key")
	}
	txt := observe.PrometheusText(rig.reg.Snapshot())
	if !strings.Contains(txt, "gateway_response_cache_blocked_total 1") {
		t.Fatal(txt)
	}
	if len(rig.bill.releases()) != 1 {
		t.Fatalf("released=%v", rig.bill.releases())
	}
}

func TestResponseCacheDeleteFailureStillBlocks(t *testing.T) {
	const reply = `{"id":"ok","choices":[{"message":{"role":"assistant","content":"违禁内容"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	defer up.Close()
	h := embedSnap(up.URL)
	rig := newCacheRig(t, h, "exact", nil)
	body := `{"model":"demo-model","temperature":0,"messages":[{"role":"user","content":"hi"}]}`
	if rig.post("/v1/chat/completions", body, testKey).Code != http.StatusOK {
		t.Fatal("prime")
	}
	snap := h.Get()
	snap.SafetyWords = []snapshot.SafetyWord{{ListID: 1, Word: "违禁"}}
	snap.SafetyRules = []snapshot.SafetyRule{{
		ID: 1, Scope: "global", Kind: "keyword", Action: "block", CheckOutput: true,
		Extra: json.RawMessage(`{"wordlist_id":1}`),
	}}
	snap.Version = "blocked"
	h.Swap(*snap)
	rig.kv.FailNextDels(1)
	blocked := rig.post("/v1/chat/completions", body, testKey)
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", blocked.Code, blocked.Body.String())
	}
	if rig.kv.Len() == 0 {
		t.Fatal("failed delete removed the key")
	}
	txt := observe.PrometheusText(rig.reg.Snapshot())
	if !strings.Contains(txt, "gateway_response_cache_delete_error_total 1") || !strings.Contains(txt, "gateway_response_cache_blocked_total 1") {
		t.Fatal(txt)
	}
}

func TestResponseCacheSkipsTruncatedAndOversized(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		pad := strings.Repeat("a", (1<<20)+32)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"`+pad+`","usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	body := `{"model":"demo-model","input":"huge"}`
	first := rig.post("/v1/embeddings", body, testKey)
	second := rig.post("/v1/embeddings", body, testKey)
	if first.Code != http.StatusOK || first.Body.Len() <= respcache.MaxBodyBytes || second.Header().Get("X-Response-Cache") != "miss" || calls.Load() != 2 || rig.kv.Sets() != 0 {
		t.Fatalf("cache=%q calls=%d sets=%d status=%d len=%d", second.Header().Get("X-Response-Cache"), calls.Load(), rig.kv.Sets(), first.Code, first.Body.Len())
	}
	big := `{"model":"demo-model","input":"` + strings.Repeat("b", respcache.MaxRequestBytes) + `"}`
	before := rig.kv.Gets()
	w := rig.post("/v1/embeddings", big, testKey)
	if w.Code != http.StatusOK || rig.kv.Gets() != before || w.Header().Get("X-Response-Cache") != "" {
		t.Fatalf("status=%d gets=%d header=%q", w.Code, rig.kv.Gets(), w.Header().Get("X-Response-Cache"))
	}
}

func TestResponseCacheGetErrorStillStores(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[1]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	rig.kv.FailNextGets(1)
	body := `{"model":"demo-model","input":"err"}`
	w := rig.post("/v1/embeddings", body, testKey)
	if w.Code != http.StatusOK || w.Header().Get("X-Response-Cache") != "miss" || rig.kv.Sets() != 1 {
		t.Fatalf("status=%d cache=%q sets=%d", w.Code, w.Header().Get("X-Response-Cache"), rig.kv.Sets())
	}
	txt := observe.PrometheusText(rig.reg.Snapshot())
	if !strings.Contains(txt, "gateway_response_cache_error_total 1") {
		t.Fatal(txt)
	}
	hit := rig.post("/v1/embeddings", body, testKey)
	if hit.Header().Get("X-Response-Cache") != "hit" || calls.Load() != 1 {
		t.Fatalf("cache=%q calls=%d", hit.Header().Get("X-Response-Cache"), calls.Load())
	}
}

func TestResponseCacheStreamReplayMatchesBytes(t *testing.T) {
	const sse = "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: {\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":1,\"total_tokens\":3}}\n\ndata: [DONE]\n"
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	body := `{"model":"demo-model","temperature":0,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	first := rig.post("/v1/chat/completions", body, testKey)
	second := rig.post("/v1/chat/completions", body, testKey)
	if second.Header().Get("Content-Type") != "text/event-stream" || second.Body.String() != first.Body.String() || second.Body.String() != sse {
		t.Fatalf("type=%q\nfirst=%q\nsecond=%q", second.Header().Get("Content-Type"), first.Body.String(), second.Body.String())
	}
	if second.Header().Get("X-Response-Cache") != "hit" || calls.Load() != 1 {
		t.Fatalf("cache=%q calls=%d", second.Header().Get("X-Response-Cache"), calls.Load())
	}
}

func TestResponseCacheHitSkipsLatencyAndInflight(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[1]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer up.Close()
	book := routing.NewMemoryBook()
	picker := routing.NewPicker(book, routing.SelectorLeastConn, 3, routing.DefaultBreaker())
	h := embedSnap(up.URL)
	rig := newCacheRig(t, h, "exact", picker)
	rig.forward.Stats = book
	body := `{"model":"demo-model","input":"lat"}`
	if rig.post("/v1/embeddings", body, testKey).Code != http.StatusOK {
		t.Fatal("prime")
	}
	lat, ok := book.LatencyMS(context.Background(), 4)
	if !ok {
		t.Fatal("miss did not record latency")
	}
	hits := book.HitCounts(context.Background())
	if hits[routing.SelectorLeastConn][4] != 1 {
		t.Fatalf("hits=%v", hits)
	}
	if rig.post("/v1/embeddings", body, testKey).Header().Get("X-Response-Cache") != "hit" {
		t.Fatal("expected hit")
	}
	again, ok := book.LatencyMS(context.Background(), 4)
	if !ok || again != lat {
		t.Fatalf("latency changed %d -> %d", lat, again)
	}
	hits = book.HitCounts(context.Background())
	if hits[routing.SelectorLeastConn][4] != 1 || book.Inflight(context.Background(), 4) != 0 {
		t.Fatalf("hits=%v inflight=%d", hits, book.Inflight(context.Background(), 4))
	}
}

func TestResponseCacheDirtyEntryForwardsAndDeletes(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[1]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer up.Close()
	rig := newCacheRig(t, embedSnap(up.URL), "exact", nil)
	body := `{"model":"demo-model","input":"dirty"}`
	if rig.post("/v1/embeddings", body, testKey).Code != http.StatusOK {
		t.Fatal("prime")
	}
	canon, err := respcache.Canonical([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	key := respcache.Key(2, 1, "/v1/embeddings", "demo-model", "inner", canon)
	raw, err := rig.kv.Get(context.Background(), key)
	if err != nil || raw == "" {
		t.Fatalf("raw=%q err=%v", raw, err)
	}
	var wire map[string]any
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		t.Fatal(err)
	}
	wire["cache_read_tokens"] = 99
	wire["prompt_tokens"] = 2
	wire["body_b64"] = "eyJwb2lzb24iOnRydWV9" // {"poison":true}
	cooked, _ := json.Marshal(wire)
	rig.kv.PutRaw(key, string(cooked))
	w := rig.post("/v1/embeddings", body, testKey)
	if strings.Contains(w.Body.String(), "poison") || calls.Load() != 2 || w.Header().Get("X-Response-Cache") != "miss" {
		t.Fatalf("cache=%q calls=%d body=%s", w.Header().Get("X-Response-Cache"), calls.Load(), w.Body.String())
	}
}
