package media

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

func TestLiteLLMMediaIsNotForwarded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &Handler{HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("protocol channel must not call an image upstream")
		return nil, nil
	})}}
	r := gin.New()
	r.POST("/v1/images/generations", func(c *gin.Context) {
		c.Set(gwctx.RequestIDKey, "rid")
		c.Set(gwctx.TargetKey, snapshot.RouteTarget{Adapter: "litellm", Modality: "image", BaseURL: "http://litellm.internal/v1"})
		h.Images(c)
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "协议转换渠道只支持对话、补全和向量") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
