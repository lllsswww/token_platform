package respcache

import (
	"context"
	"strings"
	"testing"
	"time"

	"token_system/internal/observe"
	"token_system/internal/snapshot"
)

func TestCanonicalIgnoresOrderMetadataNullAndZeroSuffix(t *testing.T) {
	a := canonKey(t, 7, 1, "/v1/embeddings", "m", "up", `{"model":"m","input":"x","metadata":{"k":1},"user":null}`)
	b := canonKey(t, 7, 1, "/v1/embeddings", "m", "up", `{"input":"x","metadata":{"k":2},"model":"m"}`)
	if a != b {
		t.Fatalf("metadata and key order changed the key\n%s\n%s", a, b)
	}
	z0 := canonKey(t, 7, 1, "/v1/chat/completions", "m", "up", `{"model":"m","temperature":0,"messages":[]}`)
	z1 := canonKey(t, 7, 1, "/v1/chat/completions", "m", "up", `{"messages":[],"model":"m","temperature":0.00}`)
	if z0 != z1 {
		t.Fatalf("0 and 0.00 diverged\n%s\n%s", z0, z1)
	}
}

func TestCanonicalKeepsSamplingFieldsAndBigSeeds(t *testing.T) {
	base := `{"messages":[],"model":"m","temperature":0`
	same := canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`}`)
	if canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"top_p":0.9}`) == same {
		t.Fatal("top_p must change the key")
	}
	if canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"stop":"END"}`) == same {
		t.Fatal("stop must change the key")
	}
	withUsage := canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"stream":true,"stream_options":{"include_usage":true}}`)
	without := canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"stream":true,"stream_options":{"include_usage":false}}`)
	if withUsage == without {
		t.Fatal("include_usage must change the key")
	}
	seedA := canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"seed":9007199254740993}`)
	seedB := canonKey(t, 1, 1, "/v1/chat/completions", "m", "up", base+`,"seed":9007199254740995}`)
	if seedA == seedB {
		t.Fatal("big integer seeds collapsed")
	}
	if canonKey(t, 1, 2, "/v1/chat/completions", "m", "up", base+`}`) == same {
		t.Fatal("epoch must change the key")
	}
	if canonKey(t, 2, 1, "/v1/chat/completions", "m", "up", base+`}`) == same {
		t.Fatal("tenant must change the key")
	}
}

func TestFingerprintIgnoresWeightAndChannel(t *testing.T) {
	one, n := Fingerprint([]snapshot.RouteTarget{
		{ChannelID: 1, UpstreamModel: "up", Weight: 1},
		{ChannelID: 9, UpstreamModel: " up ", Weight: 50},
	})
	if one != "up" || n != 1 {
		t.Fatalf("fingerprint=%q n=%d", one, n)
	}
	many, n := Fingerprint([]snapshot.RouteTarget{
		{ChannelID: 2, UpstreamModel: "b", Weight: 1},
		{ChannelID: 1, UpstreamModel: "a", Weight: 9},
	})
	if many != "a;b" || n != 2 {
		t.Fatalf("fingerprint=%q n=%d", many, n)
	}
}

func TestBypassReasons(t *testing.T) {
	okBody := []byte(`{"model":"m","input":"hello"}`)
	cases := []struct {
		name      string
		path      string
		body      []byte
		internal  bool
		retry     bool
		degraded  string
		visible   int
		upstreams int
		reason    string
	}{
		{name: "path", path: "/v1/models", body: okBody, visible: 1, reason: "path"},
		{name: "internal", path: PathEmbeddings, body: okBody, internal: true, visible: 1, reason: "internal"},
		{name: "retry", path: PathEmbeddings, body: okBody, retry: true, visible: 1, reason: "retry"},
		{name: "degraded", path: PathEmbeddings, body: okBody, degraded: "other", visible: 1, reason: "degraded"},
		{name: "large", path: PathEmbeddings, body: bytesRepeat(MaxRequestBytes + 1), visible: 1, reason: "body_too_large"},
		{name: "no route", path: PathEmbeddings, body: okBody, reason: "no_route"},
		{name: "multi", path: PathEmbeddings, body: okBody, visible: 2, upstreams: 2, reason: "multi_upstream"},
		{name: "temp", path: PathChat, body: []byte(`{"model":"m","messages":[]}`), visible: 1, upstreams: 1, reason: "ineligible"},
		{name: "tools", path: PathChat, body: []byte(`{"model":"m","temperature":0,"tools":[{}]}`), visible: 1, upstreams: 1, reason: "ineligible"},
		{name: "n", path: PathChat, body: []byte(`{"model":"m","temperature":0,"n":2}`), visible: 1, upstreams: 1, reason: "ineligible"},
		{name: "empty input", path: PathEmbeddings, body: []byte(`{"model":"m","input":""}`), visible: 1, upstreams: 1, reason: "ineligible"},
		{name: "ok", path: PathEmbeddings, body: okBody, visible: 1, upstreams: 1, reason: ""},
	}
	for _, tc := range cases {
		if got := BypassReason(tc.path, tc.body, tc.internal, tc.retry, tc.degraded, tc.visible, tc.upstreams); got != tc.reason {
			t.Fatalf("%s: got %q want %q", tc.name, got, tc.reason)
		}
	}
}

func TestStoreAndDirtyAndGetError(t *testing.T) {
	kv := NewMemory()
	reg := observe.NewRegistry("t")
	cache := New(kv, "exact", time.Minute, 1, reg)
	ctx := context.Background()
	cache.Store(ctx, "k", StoreRequest{Path: PathEmbeddings, Status: 500, Body: []byte(`{"usage":{"prompt_tokens":1}}`), UsageFound: true})
	cache.Store(ctx, "k", StoreRequest{Path: PathEmbeddings, Status: 200, Body: bytesRepeat(MaxBodyBytes + 1), UsageFound: true, Prompt: 1, Truncated: true})
	cache.Store(ctx, "k", StoreRequest{Path: PathEmbeddings, Status: 200, Body: []byte(`{}`), UsageFound: false})
	if kv.Len() != 0 {
		t.Fatalf("uncacheable responses were stored: %d", kv.Len())
	}
	cache.Store(ctx, "k", StoreRequest{
		Path: PathEmbeddings, Status: 200, ContentType: "application/json",
		Body: []byte(`{"ok":true}`), UsageFound: true, Prompt: 3, Completion: 0, Total: 3, ChannelID: 9,
	})
	if kv.Len() != 1 || kv.Sets() != 1 {
		t.Fatalf("len=%d sets=%d", kv.Len(), kv.Sets())
	}
	ent, err := cache.Get(ctx, "k")
	if err != nil || string(ent.Body) != `{"ok":true}` || ent.PromptTokens != 3 || ent.ChannelID != 9 {
		t.Fatalf("ent=%+v err=%v", ent, err)
	}
	kv.PutRaw("k", `{"status":200,"content_type":"application/json","body_b64":"e30=","prompt_tokens":3,"cache_read_tokens":4,"cache_write_tokens":0}`)
	if _, err := cache.Get(ctx, "k"); err != ErrDirty {
		t.Fatalf("dirty err=%v", err)
	}
	if kv.Len() != 0 {
		t.Fatal("dirty entry was not deleted")
	}
	kv.FailNextGets(1)
	if _, err := cache.Get(ctx, "missing"); err == nil || err == ErrMiss {
		t.Fatalf("get error=%v", err)
	}
	txt := observe.PrometheusText(reg.Snapshot())
	if !strings.Contains(txt, "gateway_response_cache_store_total{path=\"/v1/embeddings\"} 1") {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, `gateway_response_cache_bypass_total{path="/v1/embeddings",reason="status"} 1`) {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, "gateway_response_cache_error_total 0") {
		t.Fatal(txt)
	}
}

func canonKey(t *testing.T, tenant, epoch int64, path, model, fp, body string) string {
	t.Helper()
	canon, err := Canonical([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return Key(tenant, epoch, path, model, fp, canon)
}

func bytesRepeat(n int) []byte {
	return []byte(strings.Repeat("a", n))
}
