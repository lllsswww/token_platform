package forward

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

func TestJoinUpstreamUsesPathRelativeToV1(t *testing.T) {
	got := joinUpstream("http://up.example/v1", "/v1/chat/completions")
	if got != "http://up.example/v1/chat/completions" {
		t.Fatalf("got %s", got)
	}
	got = joinUpstream("http://up.example/v1/", "/v1/chat/completions")
	if got != "http://up.example/v1/chat/completions" {
		t.Fatalf("trailing slash: %s", got)
	}
	if joinUpstream("http://up.example/v1", "/v1/chat/completions") == "http://up.example/v1/v1/chat/completions" {
		t.Fatal("must not append the full /v1 path onto base_url")
	}
	got = joinUpstream("http://up.example/v1", "/v1/embeddings")
	if got != "http://up.example/v1/embeddings" {
		t.Fatalf("suffix should follow client path, got %s", got)
	}
}

func TestJoinUpstreamKeepsFullChatEndpoint(t *testing.T) {
	const want = "https://open.bigmodel.cn/api/paas/v4/chat/completions"
	for _, base := range []string{want, want + "/"} {
		got := joinUpstream(base, "/v1/chat/completions")
		if got != want {
			t.Fatalf("base %s joined to %s", base, got)
		}
	}
	got := joinUpstream("https://dashscope.example/compatible-mode/v1", "/v1/chat/completions")
	if got != "https://dashscope.example/compatible-mode/v1/chat/completions" {
		t.Fatalf("version prefix: %s", got)
	}
	got = joinUpstream("http://up.example/v1/", "/v1/embeddings")
	if got != "http://up.example/v1/embeddings" {
		t.Fatalf("embeddings: %s", got)
	}
}

func TestPrepareUpstreamBodyAsksStreamForUsage(t *testing.T) {
	raw := []byte(`{"model":"demo","stream":true,"messages":[]}`)
	got := prepareUpstreamBody(raw, "/v1/chat/completions", "upstream-demo")
	if !bytes.Contains(got, []byte(`"include_usage":true`)) || !bytes.Contains(got, []byte(`"upstream-demo"`)) {
		t.Fatalf("%s", got)
	}
	again := prepareUpstreamBody(got, "/v1/chat/completions", "upstream-demo")
	if string(again) != string(got) {
		t.Fatalf("second pass changed body: %s", again)
	}
	embed := prepareUpstreamBody([]byte(`{"model":"emb","stream":true}`), "/v1/embeddings", "")
	if bytes.Contains(embed, []byte("include_usage")) {
		t.Fatalf("embeddings must keep the client body, got %s", embed)
	}
}

func TestLiteLLMDropsTenantAndUsesHopKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var tenant, auth, reqID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenant = r.Header.Get("X-Tenant-Id")
		auth = r.Header.Get("Authorization")
		reqID = r.Header.Get("X-Request-Id")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"prompt_tokens":1,"completion_tokens":2}}`))
	}))
	defer srv.Close()
	fwd := New(time.Second)
	fwd.Client = srv.Client()
	call := func(adapter string) {
		tenant, auth, reqID = "", "", ""
		r := gin.New()
		r.POST("/v1/chat/completions", func(c *gin.Context) {
			c.Set(gwctx.RequestIDKey, "req-1")
			c.Set(gwctx.TenantIDKey, int64(7))
			c.Set(gwctx.PublicModelKey, "claude-sonnet")
			c.Set(gwctx.RawBodyKey, []byte(`{"model":"claude-sonnet","messages":[]}`))
			c.Set(gwctx.TargetKey, snapshot.RouteTarget{
				ChannelID: 3, BaseURL: srv.URL + "/v1", Credential: "hop-key",
				Adapter: adapter, UpstreamModel: "anthropic/claude-sonnet",
			})
			c.Request.Header.Set("Authorization", "Bearer sk-customer")
			c.Request.Header.Set("X-Tenant-Id", "99")
			fwd.Handle(c)
		})
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d %s", w.Code, w.Body.String())
		}
	}
	call("litellm")
	if tenant != "" || auth != "Bearer hop-key" || reqID != "req-1" {
		t.Fatalf("litellm tenant %q auth %q req %q", tenant, auth, reqID)
	}
	call("")
	if tenant != "7" || auth != "Bearer hop-key" {
		t.Fatalf("direct tenant %q auth %q", tenant, auth)
	}
}

func TestSetTenantHeaderDropsClientValue(t *testing.T) {
	h := make(http.Header)
	h.Set("X-Tenant-Id", "99")
	setTenantHeader(h, "", 0)
	if h.Get("X-Tenant-Id") != "" {
		t.Fatalf("unset tenant kept %q", h.Get("X-Tenant-Id"))
	}
	h.Set("X-Tenant-Id", "99")
	setTenantHeader(h, "", 7)
	if h.Get("X-Tenant-Id") != "7" {
		t.Fatalf("authenticated tenant %q", h.Get("X-Tenant-Id"))
	}
	h.Set("X-Tenant-Id", "99")
	setTenantHeader(h, "litellm", 7)
	if h.Get("X-Tenant-Id") != "" {
		t.Fatalf("litellm kept %q", h.Get("X-Tenant-Id"))
	}
}

func TestExchangeDropsSpoofedTenant(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var tenant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tenant = r.Header.Get("X-Tenant-Id")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	fwd := New(time.Second)
	fwd.Client = srv.Client()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.Header.Set("X-Tenant-Id", "99")
	c.Set(gwctx.RequestIDKey, "req-2")
	c.Set(gwctx.PublicModelKey, "m")
	c.Set(gwctx.RawBodyKey, []byte(`{"model":"m","messages":[]}`))
	res := fwd.exchange(c, snapshot.RouteTarget{ChannelID: 3, BaseURL: srv.URL + "/v1"}, "hop-key", time.Second, true, false, forwardOpts{}, 1)
	if tenant != "" || res.status != http.StatusServiceUnavailable {
		t.Fatalf("tenant %q status %d", tenant, res.status)
	}
}

func TestCaptureKeepsStreamTail(t *testing.T) {
	buf := &limitedBuffer{limit: 128}
	head := bytes.Repeat([]byte("x"), 400)
	_, _ = buf.Write(append([]byte("data: {\"choices\":[{\"delta\":{\"content\":\""), append(head, []byte("\"}}]}\n\n")...)...))
	_, _ = buf.Write([]byte("data: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\n"))
	got := buf.bytes()
	if len(got) > 128 || !bytes.Contains(got, []byte(`"prompt_tokens":3`)) {
		t.Fatalf("tail lost usage len=%d body=%s", len(got), got)
	}
}
