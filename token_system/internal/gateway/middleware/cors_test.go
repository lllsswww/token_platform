package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// A browser never needs to send the internal step headers; only server-to-server
// callers do. They must not appear in the preflight answer.
func TestCORSDoesNotAllowInternalHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(CORS())
	r.POST("/v1/chat/completions", func(c *gin.Context) { c.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	req.Header.Set("Origin", "https://portal.example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d", w.Code)
	}
	allow := w.Header().Get("Access-Control-Allow-Headers")
	for _, h := range []string{"X-Internal-Key", "X-Parent-Request-Id"} {
		if strings.Contains(strings.ToLower(allow), strings.ToLower(h)) {
			t.Fatalf("%s must not be a browser-allowed header: %q", h, allow)
		}
	}
	if !strings.Contains(allow, "Authorization") {
		t.Fatalf("Authorization must stay allowed for playground calls: %q", allow)
	}
}
