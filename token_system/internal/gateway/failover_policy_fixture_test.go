package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/respcache"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
)

func TestFixturePolicyTightensOneModel(t *testing.T) {
	var demoA, demoB, otherA, otherB upstreamHit
	da := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		demoA.note(r, 0)
		writeStatus(w, http.StatusBadGateway, `{"error":"a"}`, nil)
	}))
	defer da.Close()
	db := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		demoB.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer db.Close()
	oa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherA.note(r, 0)
		writeStatus(w, http.StatusBadGateway, `{"error":"a"}`, nil)
	}))
	defer oa.Close()
	ob := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherB.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer ob.Close()
	one := 1
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {
				{ChannelID: 1, Priority: 0, UpstreamModel: "inner", BaseURL: db.URL + "/v1", Credential: "k", Weight: 1},
				{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: da.URL + "/v1", Credential: "k", Weight: 1},
			},
			"other-model": {
				{ChannelID: 3, Priority: 5, UpstreamModel: "inner", BaseURL: oa.URL + "/v1", Credential: "k", Weight: 1},
				{ChannelID: 4, Priority: 0, UpstreamModel: "inner", BaseURL: ob.URL + "/v1", Credential: "k", Weight: 1},
			},
		},
		RoutePolicies: []snapshot.RoutePolicy{{Scope: "model", PublicModel: "demo-model", FailoverAttempts: &one}},
	})
	rig := newFailoverRig(t, h, 2, 0, "off", false, "off")
	stopped := rig.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	moved := rig.post("/v1/chat/completions", `{"model":"other-model","messages":[]}`, testKey)
	if stopped.Code != http.StatusBadGateway || demoA.calls.Load() != 1 || demoB.calls.Load() != 0 {
		t.Fatalf("tight status=%d a=%d b=%d", stopped.Code, demoA.calls.Load(), demoB.calls.Load())
	}
	if moved.Code != http.StatusOK || otherA.calls.Load() != 1 || otherB.calls.Load() != 1 {
		t.Fatalf("other status=%d a=%d b=%d", moved.Code, otherA.calls.Load(), otherB.calls.Load())
	}
}

func TestFixtureTenantCacheAndAttemptsBothApply(t *testing.T) {
	var first, second upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.note(r, 0)
		writeStatus(w, http.StatusBadGateway, `{"error":"a"}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"embedding":[0.2]}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`, nil)
	}))
	defer b.Close()
	one := 1
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{"demo-model": {
			{ChannelID: 1, Priority: 0, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1},
			{ChannelID: 2, Priority: 0, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1},
		}},
		RoutePolicies: []snapshot.RoutePolicy{
			{Scope: "tenant", TenantID: 2, Cache: "off"},
			{Scope: "tenant_model", TenantID: 2, PublicModel: "demo-model", FailoverAttempts: &one},
		},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	kv := respcache.NewMemory()
	reg := observe.NewRegistry("policy")
	cache := respcache.New(kv, "exact", time.Minute, 1, reg)
	book := routing.NewMemoryBook()
	picker := routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker())
	fwd := forward.New(5 * time.Second)
	engine := New(Deps{
		Holder: h, Picker: picker, Forward: fwd, Tokens: mem, Touch: mem,
		ResponseCache: cache, FailoverAttempts: 2, Metrics: reg,
	})
	w := authedPost(engine, "/v1/embeddings", `{"model":"demo-model","input":"hello"}`, testKey)
	if w.Code != http.StatusBadGateway || first.calls.Load() != 1 || second.calls.Load() != 0 || kv.Gets() != 0 || kv.Sets() != 0 {
		t.Fatalf("status=%d b=%d gets=%d sets=%d body=%s", w.Code, second.calls.Load(), kv.Gets(), kv.Sets(), w.Body.String())
	}
}

func TestFixtureCacheOffPolicySkipsOneModel(t *testing.T) {
	var demo, other upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		demo.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`, nil)
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"embedding":[0.3]}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`, nil)
	}))
	defer b.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model":  {{ChannelID: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1}},
			"other-model": {{ChannelID: 2, UpstreamModel: "inner", BaseURL: b.URL + "/v1", Credential: "k", Weight: 1}},
		},
		RoutePolicies: []snapshot.RoutePolicy{{Scope: "model", PublicModel: "demo-model", Cache: "off"}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	kv := respcache.NewMemory()
	cache := respcache.New(kv, "exact", time.Minute, 1, observe.NewRegistry("policy"))
	book := routing.NewMemoryBook()
	engine := New(Deps{
		Holder: h, Picker: routing.NewPicker(book, routing.SelectorWeightedRR, 3, routing.DefaultBreaker()),
		Forward: forward.New(5 * time.Second), Tokens: mem, Touch: mem, ResponseCache: cache, FailoverAttempts: 1,
	})
	body := `{"model":"demo-model","input":"hello"}`
	for i := 0; i < 2; i++ {
		w := authedPost(engine, "/v1/embeddings", body, testKey)
		if w.Code != http.StatusOK {
			t.Fatalf("demo status=%d body=%s", w.Code, w.Body.String())
		}
	}
	if demo.calls.Load() != 2 || kv.Len() != 0 {
		t.Fatalf("demo calls=%d cached=%d gets=%d", demo.calls.Load(), kv.Len(), kv.Gets())
	}
	otherBody := `{"model":"other-model","input":"hello"}`
	first := authedPost(engine, "/v1/embeddings", otherBody, testKey)
	second := authedPost(engine, "/v1/embeddings", otherBody, testKey)
	if first.Header().Get("X-Response-Cache") != "miss" || second.Header().Get("X-Response-Cache") != "hit" || other.calls.Load() != 1 {
		t.Fatalf("other cache %q %q calls=%d", first.Header().Get("X-Response-Cache"), second.Header().Get("X-Response-Cache"), other.calls.Load())
	}
}

func TestFixtureProcessCacheOffIgnoresPolicy(t *testing.T) {
	var hit upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":1,"completion_tokens":0,"total_tokens":1}}`, nil)
	}))
	defer a.Close()
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes:  map[string][]snapshot.RouteTarget{"demo-model": {{ChannelID: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "k", Weight: 1}}},
		RoutePolicies: []snapshot.RoutePolicy{{Scope: "model", PublicModel: "demo-model", Cache: "exact"}},
	})
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(testKey), tokenstore.Record{TokenID: 1, TenantID: 2, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	kv := respcache.NewMemory()
	cache := respcache.New(kv, "off", time.Minute, 1, observe.NewRegistry("off"))
	engine := New(Deps{
		Holder: h, Picker: routing.NewPicker(routing.NewMemoryBook(), routing.SelectorWeightedRR, 3, routing.DefaultBreaker()),
		Forward: forward.New(5 * time.Second), Tokens: mem, Touch: mem, ResponseCache: cache,
	})
	for i := 0; i < 2; i++ {
		w := authedPost(engine, "/v1/embeddings", `{"model":"demo-model","input":"hello"}`, testKey)
		if w.Code != http.StatusOK || w.Header().Get("X-Response-Cache") != "" {
			t.Fatalf("status=%d cache=%q", w.Code, w.Header().Get("X-Response-Cache"))
		}
	}
	if hit.calls.Load() != 2 || kv.Sets() != 0 {
		t.Fatalf("calls=%d sets=%d", hit.calls.Load(), kv.Sets())
	}
}

func TestFixtureKeyRotation(t *testing.T) {
	var primary, extra, other upstreamHit
	a := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer extra-key":
			extra.note(r, 0)
			writeStatus(w, http.StatusOK, jsonOK(), nil)
		default:
			primary.note(r, 0)
			writeStatus(w, http.StatusOK, jsonOK(), nil)
		}
	}))
	defer a.Close()
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer b.Close()
	routes := []snapshot.RouteTarget{{ChannelID: 1, UpstreamModel: "inner", BaseURL: a.URL + "/v1", Credential: "primary-key", Weight: 1}}
	channels := []snapshot.ChannelMeta{{ID: 1, Slots: []snapshot.CredentialSlot{{Slot: 1, Credential: "extra-key"}}}}
	off := newFailoverRig(t, chatSnap(routes, nil, channels), 1, 0, "off", false, "off")
	w := off.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if w.Code != http.StatusOK || primary.calls.Load() != 1 || extra.calls.Load() != 0 || primary.auths()[0] != "Bearer primary-key" {
		t.Fatalf("off status=%d primary=%d extra=%d auth=%v", w.Code, primary.calls.Load(), extra.calls.Load(), primary.auths())
	}

	primary = upstreamHit{}
	extra = upstreamHit{}
	on := newFailoverRig(t, chatSnap(routes, nil, channels), 1, 0, "off", true, "off")
	first := on.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	second := on.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("on %d %d", first.Code, second.Code)
	}
	seen := map[string]bool{}
	for _, auth := range append(primary.auths(), extra.auths()...) {
		seen[auth] = true
	}
	if !seen["Bearer primary-key"] || !seen["Bearer extra-key"] {
		t.Fatalf("rotation did not walk both slots: %v %v", primary.auths(), extra.auths())
	}

	var slotA, slotB upstreamHit
	slotSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer slot-b" {
			slotB.note(r, 0)
			writeStatus(w, http.StatusTooManyRequests, `{"error":"b"}`, map[string]string{"Retry-After": "4"})
			return
		}
		slotA.note(r, 0)
		writeStatus(w, http.StatusOK, jsonOK(), nil)
	}))
	defer slotSrv.Close()
	rot := newFailoverRig(t, chatSnap([]snapshot.RouteTarget{{
		ChannelID: 9, UpstreamModel: "inner", BaseURL: slotSrv.URL + "/v1", Credential: "slot-a", Weight: 1,
	}}, nil, []snapshot.ChannelMeta{{ID: 9, Slots: []snapshot.CredentialSlot{{Slot: 1, Credential: "slot-b"}}}}), 1, 0, "off", true, "off")
	// The counter starts at 1, so the first request begins on slot 1.
	got := rot.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if got.Code != http.StatusOK || got.Header().Get("X-Route-Attempts") != "1" || slotB.calls.Load() != 1 || slotA.calls.Load() != 1 {
		t.Fatalf("slot status=%d attempts=%q a=%d b=%d", got.Code, got.Header().Get("X-Route-Attempts"), slotA.calls.Load(), slotB.calls.Load())
	}

	var badA, badB, secondCh upstreamHit
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer bad-b" {
			badB.note(r, 0)
			writeStatus(w, http.StatusTooManyRequests, `{"error":"b"}`, map[string]string{"Retry-After": "2"})
			return
		}
		badA.note(r, 0)
		writeStatus(w, http.StatusTooManyRequests, `{"error":"a"}`, map[string]string{"Retry-After": "1"})
	}))
	defer bad.Close()
	nextSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondCh.note(r, 0)
		writeStatus(w, http.StatusTooManyRequests, `{"error":"next"}`, map[string]string{"Retry-After": "11"})
	}))
	defer nextSrv.Close()
	both := newFailoverRig(t, chatSnap([]snapshot.RouteTarget{
		{ChannelID: 3, Priority: 5, UpstreamModel: "inner", BaseURL: bad.URL + "/v1", Credential: "bad-a", Weight: 1},
		{ChannelID: 4, Priority: 0, UpstreamModel: "inner", BaseURL: nextSrv.URL + "/v1", Credential: "next-key", Weight: 1},
	}, nil, []snapshot.ChannelMeta{{ID: 3, Slots: []snapshot.CredentialSlot{{Slot: 1, Credential: "bad-b"}}}}), 2, 0, "off", true, "off")
	final := both.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if final.Code != http.StatusTooManyRequests || final.Header().Get("Retry-After") != "11" || secondCh.calls.Load() != 1 || badA.calls.Load() != 1 || badB.calls.Load() != 1 {
		t.Fatalf("final status=%d retry=%q a=%d b=%d next=%d body=%s", final.Code, final.Header().Get("Retry-After"), badA.calls.Load(), badB.calls.Load(), secondCh.calls.Load(), final.Body.String())
	}

	down := newFailoverRig(t, chatSnap(routes, nil, channels), 1, 0, "off", true, "off")
	down.kv.Fail(true)
	ok := down.post("/v1/chat/completions", `{"model":"demo-model","messages":[]}`, testKey)
	if ok.Code != http.StatusOK || strings.Contains(ok.Body.String(), "rate") {
		t.Fatalf("redis down status=%d body=%s", ok.Code, ok.Body.String())
	}

	var img upstreamHit
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		img.note(r, 0)
		writeStatus(w, http.StatusOK, `{"data":[{"url":"http://img"}]}`, nil)
	}))
	defer imgSrv.Close()
	imgH := holder.New()
	imgH.Swap(snapshot.Snapshot{
		Version: "fixture",
		Routes: map[string][]snapshot.RouteTarget{"pic": {{
			ChannelID: 1, Modality: "image", UpstreamModel: "pic", BaseURL: imgSrv.URL + "/v1", Credential: "primary-key", Weight: 1,
		}}},
		Channels: channels,
	})
	images := newFailoverRig(t, imgH, 2, 0, "off", true, "off")
	pic := images.post("/v1/images/generations", `{"model":"pic","prompt":"cat","size":"1:1"}`, testKey)
	if pic.Code != http.StatusOK || img.calls.Load() != 1 || len(img.auths()) != 1 || img.auths()[0] != "Bearer primary-key" {
		t.Fatalf("image status=%d calls=%d auth=%v body=%s", pic.Code, img.calls.Load(), img.auths(), pic.Body.String())
	}
}
