package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/respcache"
	"token_system/internal/observe"
	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

func TestResponseCacheBypassDoesNotTouchRedis(t *testing.T) {
	gin.SetMode(gin.TestMode)
	kv := respcache.NewMemory()
	cache := respcache.New(kv, "exact", time.Minute, 1, observe.NewRegistry("t"))
	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "1",
		Routes: map[string][]snapshot.RouteTarget{
			"m": {{ChannelID: 1, UpstreamModel: "up", BaseURL: "http://up/v1"}},
		},
	})
	body := []byte(`{"model":"m","input":"hello"}`)
	flags := []struct {
		name string
		set  func(*gin.Context)
	}{
		{name: "internal", set: func(c *gin.Context) { c.Set(gwctx.InternalStepKey, true) }},
		{name: "retry", set: func(c *gin.Context) { c.Set(gwctx.IsRetryKey, true) }},
		{name: "degraded", set: func(c *gin.Context) { c.Set(gwctx.DegradedToKey, "other") }},
	}
	for _, tc := range flags {
		r := gin.New()
		r.POST("/v1/embeddings", func(c *gin.Context) {
			c.Set(gwctx.TenantIDKey, int64(2))
			c.Set(gwctx.PublicModelKey, "m")
			c.Set(gwctx.RawBodyKey, body)
			tc.set(c)
		}, ResponseCache(h, cache), func(c *gin.Context) { c.Status(http.StatusNoContent) })
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil)
		r.ServeHTTP(w, req)
		if w.Code != http.StatusNoContent {
			t.Fatalf("%s status=%d", tc.name, w.Code)
		}
		if w.Header().Get("X-Response-Cache") != "" {
			t.Fatalf("%s wrote a cache header", tc.name)
		}
	}
	if kv.Gets() != 0 || kv.Sets() != 0 {
		t.Fatalf("redis gets=%d sets=%d", kv.Gets(), kv.Sets())
	}
}
