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

	"token_system/internal/admission"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/respcache"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

// 测试替身：httptest 上游，不代表已接通集群。

type upstreamHit struct {
	calls atomic.Int32
	mu    sync.Mutex
	auth  []string
	extra []string
	wait  atomic.Int64
}

func (h *upstreamHit) note(r *http.Request, waited time.Duration) {
	h.calls.Add(1)
	h.mu.Lock()
	h.auth = append(h.auth, r.Header.Get("Authorization"))
	h.extra = append(h.extra, r.Header.Get("Set-Cookie"))
	h.mu.Unlock()
	if waited > 0 {
		h.wait.Store(int64(waited))
	}
}

func (h *upstreamHit) auths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := append([]string(nil), h.auth...)
	return out
}

type failoverRig struct {
	engine *gin.Engine
	book   *routing.MemoryBook
	kv     *routing.MemKV
	usage  *usage.MemoryEmitter
	bill   *safeBill
	spans  []observe.Span
	spanMu sync.Mutex
}

func newFailoverRig(t *testing.T, h *holder.Holder, attempts int, budget time.Duration, sticky string, rotate bool, cacheMode string) *failoverRig {
	t.Helper()
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{
		TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	mem.Put(tokenhash.SumHex(otherKey), tokenstore.Record{
		TokenID: 8, TenantID: 3, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	book := routing.NewMemoryBook()
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	emitter := usage.NewMemoryEmitter()
	fwd := forward.New(30 * time.Second)
	fwd.OnComplete = usage.NewCollector(emitter).OnComplete
	fwd.Stats = book
	reg := observe.NewRegistry("failover")
	var cache *respcache.Cache
	if cacheMode != "" {
		cache = respcache.New(respcache.NewMemory(), cacheMode, time.Minute, 1, reg)
	}
	bill := &safeBill{}
	kv := routing.NewMemKV()
	rig := &failoverRig{book: book, kv: kv, usage: emitter, bill: bill}
	tracer := &observe.Tracer{Sink: func(_ string, spans []observe.Span) {
		rig.spanMu.Lock()
		rig.spans = append([]observe.Span(nil), spans...)
		rig.spanMu.Unlock()
	}}
	rig.engine = New(Deps{
		Holder: h, Picker: picker, Forward: fwd, Tokens: mem, Touch: mem,
		Billing: bill, Metrics: reg, Tracer: tracer, ResponseCache: cache,
		FailoverAttempts: attempts, FailoverBudget: budget, StickyRoute: sticky, StickyTTL: 2 * time.Second,
		KeyRotation: rotate, RouteKV: kv,
	})
	return rig
}

func (r *failoverRig) post(path, body, key string) *httptest.ResponseRecorder {
	return authedPost(r.engine, path, body, key)
}

func (r *failoverRig) routeSpans() []observe.Span {
	r.spanMu.Lock()
	defer r.spanMu.Unlock()
	out := []observe.Span{}
	for _, sp := range r.spans {
		if sp.Name == "route_attempt" {
			out = append(out, sp)
		}
	}
	return out
}

func chatSnap(routes []snapshot.RouteTarget, policies []snapshot.RoutePolicy, channels []snapshot.ChannelMeta) *holder.Holder {
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture", Routes: map[string][]snapshot.RouteTarget{"demo-model": routes},
		RoutePolicies: policies, Channels: channels,
	})
	return h
}

func jsonOK() string {
	return `{"id":"x","choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
}

func writeStatus(w http.ResponseWriter, code int, body string, hdr map[string]string) {
	for k, v := range hdr {
		w.Header().Set(k, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}

func TestFixtureDefaultAttemptDoesNotFailover(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		w.Header().Set("Set-Cookie", "from-b=1")
		writeStatus(w, http.StatusBadGateway, `{"error":"b"}`, nil)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 1, time.Millisecond, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusBadGateway || first.calls.Load() != 0 || second.calls.Load() != 1 {
		t.Fatalf("status=%d a=%d b=%d body=%s", w.Code, first.calls.Load(), second.calls.Load(), w.Body.String())
	}
	if w.Header().Get("X-Route-Attempts") != "" {
		t.Fatalf("default path should not advertise attempts, got %q", w.Header().Get("X-Route-Attempts"))
	}
}

func TestFixtureFailoverSuccessAndStickyHeaders(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		w.Header().Set("Set-Cookie", "abandoned=1")
		w.Header().Set("Retry-After", "9")
		writeStatus(w, http.StatusBadGateway, `{"error":"a"}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), map[string]string{"X-From": "b"})
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 10, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "secret-a", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "secret-b", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[{"role":"user","content":"secret-a"}]}`, testKey)
	if w.Code != http.StatusOK || w.Header().Get("X-Route-Attempts") != "2" || w.Header().Get("X-Target-Channel") != "2" {
		t.Fatalf("status=%d attempts=%q channel=%q body=%s", w.Code, w.Header().Get("X-Route-Attempts"), w.Header().Get("X-Target-Channel"), w.Body.String())
	}
	if strings.Contains(w.Header().Get("Set-Cookie"), "abandoned") || w.Header().Get("Retry-After") == "9" {
		t.Fatalf("abandoned headers leaked: %v", w.Header())
	}
	if first.calls.Load() != 1 || second.calls.Load() != 1 {
		t.Fatalf("calls a=%d b=%d", first.calls.Load(), second.calls.Load())
	}
	if rig.usage.Len() != 1 || rig.usage.Events[0].ChannelID != 2 || rig.usage.Events[0].IsRetry {
		t.Fatalf("usage %+v", rig.usage.Events)
	}
	if rig.bill.frozenCount() != 1 || len(rig.bill.releases()) != 0 {
		t.Fatalf("frozen=%d released=%v", rig.bill.frozenCount(), rig.bill.releases())
	}
	raw, _ := json.Marshal(rig.spans)
	if strings.Contains(string(raw), "secret-a") || strings.Contains(string(raw), "Authorization") {
		t.Fatalf("trace leaked %s", raw)
	}
	var sawFail, sawCommit bool
	for _, sp := range rig.routeSpans() {
		if sp.Attrs["result"] == "failed_over" {
			sawFail = true
		}
		if sp.Attrs["result"] == "committed" && sp.Attrs["channel_id"] == "2" {
			sawCommit = true
		}
		if sp.Attrs["cache_bypass"] != "" && sp.Attrs["cache_bypass"] != "path" && sp.Attrs["cache_bypass"] != "ineligible" && sp.Attrs["cache_bypass"] != "multi_upstream" {
			t.Fatalf("unexpected bypass %q", sp.Attrs["cache_bypass"])
		}
	}
	if !sawFail || !sawCommit {
		t.Fatalf("spans %+v", rig.routeSpans())
	}
}

func TestFixtureDoesNotSwitchClientOrUpstreamErrors(t *testing.T) {
	for _, code := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		var first, second upstreamHit
		a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			first.note(r, 0)
			writeStatus(w, code, `{"error":"stay"}`, nil)
		}))
		b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			second.note(r, 0)
			writeStatus(w, http.StatusOK, jsonOK(), nil)
		}))
		h := chatSnap([]snapshot.RouteTarget{
			{ChannelID: 1, Priority: 5, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
			{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
		}, nil, nil)
		rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
		w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
		a.Close()
		b.Close()
		if w.Code != code || second.calls.Load() != 0 || first.calls.Load() != 1 {
			t.Fatalf("code=%d status=%d a=%d b=%d", code, w.Code, first.calls.Load(), second.calls.Load())
		}
	}
}

func TestFixtureSSEDoesNotSwitch(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: hi\n\n")
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 3, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || second.calls.Load() != 0 || !strings.Contains(w.Body.String(), "data: hi") {
		t.Fatalf("status=%d b=%d body=%s", w.Code, second.calls.Load(), w.Body.String())
	}
}

func TestFixtureBothFailReleaseFinalUsage(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusServiceUnavailable, `{"error":"a"}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusServiceUnavailable, `{"error":"b"}`, map[string]string{"X-From": "final"})
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 4, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("X-Target-Channel") != "2" || w.Header().Get("X-From") != "final" {
		t.Fatalf("status=%d channel=%q from=%q", w.Code, w.Header().Get("X-Target-Channel"), w.Header().Get("X-From"))
	}
	if rig.usage.Len() != 1 || rig.usage.Events[0].ChannelID != 2 || rig.bill.frozenCount() != 1 || len(rig.bill.releases()) != 1 {
		t.Fatalf("usage=%d frozen=%d released=%d", rig.usage.Len(), rig.bill.frozenCount(), len(rig.bill.releases()))
	}
}

func TestFixtureRetryAfterAndBreakerStayClosed(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusTooManyRequests, `{"error":"a"}`, map[string]string{"Retry-After": "3"})
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusTooManyRequests, `{"error":"b"}`, map[string]string{"Retry-After": "8"})
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 4, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "8" || second.calls.Load() != 1 {
		t.Fatalf("status=%d retry=%q b=%d body=%s", w.Code, w.Header().Get("Retry-After"), second.calls.Load(), w.Body.String())
	}
	if st := rig.book.BreakerOf(context.Background(), 1).Effective(time.Now()); st != routing.BreakerClosed {
		t.Fatalf("breaker %s", st)
	}
	if st := rig.book.BreakerOf(context.Background(), 2).Effective(time.Now()); st != routing.BreakerClosed {
		t.Fatalf("breaker2 %s", st)
	}
}

func TestFixtureBudgetBoundsSecondAttempt(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		first.calls.Add(1)
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
		first.wait.Store(int64(time.Since(start)))
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		second.calls.Add(1)
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
		second.wait.Store(int64(time.Since(start)))
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 4, TimeoutMs: 400, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 1500*time.Millisecond, "off", false, "off")
	start := time.Now()
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	elapsed := time.Since(start)
	if first.calls.Load() != 1 || second.calls.Load() != 1 {
		t.Fatalf("a=%d b=%d status=%d", first.calls.Load(), second.calls.Load(), w.Code)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("elapsed %s", elapsed)
	}
	if time.Duration(second.wait.Load()) > 1300*time.Millisecond {
		t.Fatalf("second timeout %s", time.Duration(second.wait.Load()))
	}
}

func TestFixtureOpenBreakersSkipUpstream(t *testing.T) {
	var first upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 7, Priority: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 8, Priority: 0, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	pol := routing.DefaultBreaker()
	for i := 0; i < 6; i++ {
		rig.book.RecordResult(context.Background(), 7, false, pol)
		rig.book.RecordResult(context.Background(), 8, false, pol)
	}
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusServiceUnavailable || first.calls.Load() != 0 {
		t.Fatalf("status=%d calls=%d body=%s", w.Code, first.calls.Load(), w.Body.String())
	}
}

func TestFixturePriorityAndSamePrioritySelector(t *testing.T) {
	var high, low upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		high.note(r, 0)
		writeStatus(w, http.StatusServiceUnavailable, `{"error":"high"}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		low.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 9, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || w.Header().Get("X-Target-Channel") != "1" || high.calls.Load() != 1 || low.calls.Load() != 1 {
		t.Fatalf("status=%d channel=%q high=%d low=%d", w.Code, w.Header().Get("X-Target-Channel"), high.calls.Load(), low.calls.Load())
	}

	var light, heavy upstreamHit
	c := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		light.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer c.Close()
	d := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		heavy.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer d.Close()
	h2 := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 0, UpstreamModel: "inner", BaseURL: c.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: d.URL + "/v1", Credential: "k", Weight: 100},
	}, nil, nil)
	rig2 := newFailoverRig(t, h2, 2, 0, "off", false, "off")
	w = rig2.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || heavy.calls.Load() != 1 || light.calls.Load() != 0 {
		t.Fatalf("selector status=%d heavy=%d light=%d channel=%q", w.Code, heavy.calls.Load(), light.calls.Load(), w.Header().Get("X-Target-Channel"))
	}
}

func TestFixtureAttemptsOneIgnoresPriority(t *testing.T) {
	var lowID, highPri upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lowID.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		highPri.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, Priority: 0, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 100},
		{ChannelID: 2, Priority: 50, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 1, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || lowID.calls.Load() != 1 || highPri.calls.Load() != 0 || w.Header().Get("X-Target-Channel") != "1" {
		t.Fatalf("status=%d low=%d high=%d channel=%q", w.Code, lowID.calls.Load(), highPri.calls.Load(), w.Header().Get("X-Target-Channel"))
	}
}

func TestFixtureTenantRouteStaysPrivate(t *testing.T) {
	var mine, other upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mine.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, TenantID: 9, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 100},
		{ChannelID: 2, TenantID: 2, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	w := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || mine.calls.Load() != 1 || other.calls.Load() != 0 {
		t.Fatalf("status=%d mine=%d other=%d", w.Code, mine.calls.Load(), other.calls.Load())
	}
}

func TestFixtureDegradeUsesFallbackModel(t *testing.T) {
	var big, cheapA, cheapB upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		big.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cheapA.note(r, 0)
		writeStatus(w, http.StatusBadGateway, `{"error":"a"}`, nil)
	}))
	defer b.Close()
	c := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cheapB.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer c.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{
			"big": {{ChannelID: 1, UpstreamModel: "big", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1}},
			"cheap": {
				{ChannelID: 2, Priority: 3, UpstreamModel: "cheap", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
				{ChannelID: 3, Priority: 0, UpstreamModel: "cheap", BaseURL: c.URL + "/v1", Credential: "k", Weight: 1},
			},
		},
		RateLimits: []snapshot.RateLimitRule{{
			Scope: admission.ScopeTokenModel, ScopeID: 1, Metric: admission.MetricRPM, Threshold: 1,
			PublicModel: "big", Action: admission.ActionDegrade, DegradeTo: "cheap",
		}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	book := routing.NewMemoryBook()
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	fwd := forward.New(5 * time.Second)
	engine := New(Deps{
		Holder: h, Picker: picker, Forward: fwd, Tokens: mem, Touch: mem,
		Stack:            admission.NewStack(admission.NewMemoryCounter(), admission.FailDeny, admission.CombineInherit, 8),
		FailoverAttempts: 2,
	})
	first := authedPost(engine, "/v1/chat/completions", `{"model":"big","messages":[]}`, testKey)
	second := authedPost(engine, "/v1/chat/completions", `{"model":"big","messages":[]}`, testKey)
	if first.Code != http.StatusOK || big.calls.Load() != 1 {
		t.Fatalf("first status=%d big=%d body=%s", first.Code, big.calls.Load(), first.Body.String())
	}
	if second.Code != http.StatusOK || big.calls.Load() != 1 || cheapA.calls.Load() != 1 || cheapB.calls.Load() != 1 || second.Header().Get("X-Target-Channel") != "3" {
		t.Fatalf("second status=%d big=%d a=%d b=%d channel=%q body=%s", second.Code, big.calls.Load(), cheapA.calls.Load(), cheapB.calls.Load(), second.Header().Get("X-Target-Channel"), second.Body.String())
	}
}

func TestFixtureImageStaysOnOneChannelAndPrimaryKey(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"url":"http://img"}]}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"url":"http://img"}]}`, nil)
	}))
	defer b.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{
			"pic": {
				{ChannelID: 1, Modality: "image", Priority: 5, UpstreamModel: "pic", BaseURL: a.URL + "/v1", Credential: "primary-key", Weight: 1},
				{ChannelID: 2, Modality: "image", Priority: 0, UpstreamModel: "pic", BaseURL: b.URL + "/v1", Credential: "other-key", Weight: 1},
			},
		},
		Channels: []snapshot.ChannelMeta{{ID: 1, Slots: []snapshot.CredentialSlot{{Slot: 1, Credential: "extra-key"}}}},
	})
	rig := newFailoverRig(t, h, 2, 0, "user", true, "off")
	w := rig.post("/v1/images/generations", `{"model":"pic","prompt":"cat","size":"1:1","user":"u1"}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	total := first.calls.Load() + second.calls.Load()
	if total != 1 {
		t.Fatalf("image calls %d %d", first.calls.Load(), second.calls.Load())
	}
	auths := append(first.auths(), second.auths()...)
	if len(auths) != 1 || auths[0] != "Bearer primary-key" && auths[0] != "Bearer other-key" {
		t.Fatalf("auth %v", auths)
	}
	if strings.Contains(auths[0], "extra-key") {
		t.Fatalf("rotated image key %v", auths)
	}
	if rig.kv.HasPrefix("route:sticky:v1:") {
		t.Fatal("image wrote a sticky key")
	}
}

func TestFixtureStickyUser(t *testing.T) {
	var aHit, bHit upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aHit.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bHit.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	routes := []snapshot.RouteTarget{
		{ChannelID: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
	}
	off := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "off", false, "off")
	_ = off.post("/v1/chat/completions", `{"model":"demo-model","messages":[],"user":"same"}`, testKey)
	_ = off.post("/v1/chat/completions", `{"model":"demo-model","messages":[],"user":"same"}`, testKey)
	if aHit.calls.Load() == 0 || bHit.calls.Load() == 0 || off.kv.HasPrefix("route:sticky:v1:") {
		t.Fatalf("off a=%d b=%d sticky=%v", aHit.calls.Load(), bHit.calls.Load(), off.kv.Keys())
	}

	aHit = upstreamHit{}
	bHit = upstreamHit{}
	on := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "user", false, "off")
	body := `{"model":"demo-model","messages":[],"user":"same"}`
	w1 := on.post("/v1/chat/completions", body, testKey)
	sets := on.kv.Sets()
	w2 := on.post("/v1/chat/completions", body, testKey)
	if w1.Code != http.StatusOK || w2.Code != http.StatusOK || w1.Header().Get("X-Target-Channel") == "" || w1.Header().Get("X-Target-Channel") != w2.Header().Get("X-Target-Channel") {
		t.Fatalf("channels %q %q status %d %d", w1.Header().Get("X-Target-Channel"), w2.Header().Get("X-Target-Channel"), w1.Code, w2.Code)
	}
	if on.kv.Sets() <= sets {
		t.Fatal("second success did not refresh the sticky key")
	}

	stuck := w2.Header().Get("X-Target-Channel")
	id := int64(1)
	if stuck == "2" {
		id = 2
	}
	pol := routing.DefaultBreaker()
	for i := 0; i < 6; i++ {
		on.book.RecordResult(context.Background(), id, false, pol)
	}
	w3 := on.post("/v1/chat/completions", body, testKey)
	if w3.Code != http.StatusOK || w3.Header().Get("X-Target-Channel") == stuck {
		t.Fatalf("break status=%d channel=%q", w3.Code, w3.Header().Get("X-Target-Channel"))
	}
	broke := false
	for _, sp := range on.routeSpans() {
		if sp.Attrs["result"] == "sticky_break" {
			broke = true
		}
	}
	if !broke {
		t.Fatalf("spans %+v", on.routeSpans())
	}

	plain := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "user", false, "off")
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader("not-json"))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("Authorization", "Bearer "+testKey)
	rec := httptest.NewRecorder()
	plain.engine.ServeHTTP(rec, req)
	if plain.kv.HasPrefix("route:sticky:v1:") {
		t.Fatal("non-json wrote sticky")
	}
	empty := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "user", false, "off")
	_ = empty.post("/v1/chat/completions", `{"model":"demo-model","messages":[],"user":""}`, testKey)
	if empty.kv.HasPrefix("route:sticky:v1:") {
		t.Fatal("empty user wrote sticky")
	}
	bigUser := strings.Repeat("u", respcache.MaxRequestBytes)
	big := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "user", false, "off")
	_ = big.post("/v1/chat/completions", `{"model":"demo-model","messages":[],"user":"`+bigUser+`"}`, testKey)
	if big.kv.HasPrefix("route:sticky:v1:") {
		t.Fatal("oversized body wrote sticky")
	}

	keys := newFailoverRig(t, chatSnap(routes, nil, nil), 1, 0, "user", false, "off")
	k1 := keys.post("/v1/chat/completions", body, testKey)
	k2 := keys.post("/v1/chat/completions", body, otherKey)
	if k1.Header().Get("X-Target-Channel") == "" || k1.Header().Get("X-Target-Channel") == k2.Header().Get("X-Target-Channel") {
		t.Fatalf("keys should be able to differ: %q %q", k1.Header().Get("X-Target-Channel"), k2.Header().Get("X-Target-Channel"))
	}

	keys.kv.Fail(true)
	w := keys.post("/v1/chat/completions", body, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("redis error status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestFixtureCacheBypassOnSpan(t *testing.T) {
	var hit upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.note(r, 0)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":2,"completion_tokens":0,"total_tokens":2}}`)
	}))
	defer a.Close()
	h := chatSnap([]snapshot.RouteTarget{
		{ChannelID: 1, UpstreamModel: "left", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		{ChannelID: 2, UpstreamModel: "right", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
	}, nil, nil)
	rig := newFailoverRig(t, h, 1, 0, "off", false, "exact")
	w := rig.post("/v1/embeddings", `{"model":"demo-model","input":"hello"}`, testKey)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	found := false
	for _, sp := range rig.routeSpans() {
		if sp.Attrs["cache_bypass"] == "multi_upstream" {
			found = true
		}
	}
	if !found {
		t.Fatalf("spans %+v", rig.routeSpans())
	}
}
