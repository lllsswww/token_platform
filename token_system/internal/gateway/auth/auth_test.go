package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func testRouter(tokens tokenstore.Store) *gin.Engine {
	r := gin.New()
	r.GET("/x", func(c *gin.Context) {
		c.Header("X-Request-Id", "rid-1")
		c.Set("gw_request_id", "rid-1")
		c.Next()
	}, Middleware(tokens, nil), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func do(r *gin.Engine, authHeader string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	r.ServeHTTP(w, req)
	return w
}

func TestAuthMissingAndBadKey(t *testing.T) {
	mem := tokenstore.NewMemory()
	r := testRouter(mem)
	for _, h := range []string{"", "Basic abc", "Bearer ", "Bearer not-a-key"} {
		w := do(r, h)
		if w.Code != http.StatusUnauthorized || !contains(w.Body.String(), httperr.CodeTokenInvalid) {
			t.Fatalf("header=%q status=%d body=%s", h, w.Code, w.Body.String())
		}
		if w.Header().Get("X-Request-Id") == "" {
			t.Fatal("missing X-Request-Id")
		}
	}
}

func TestAuthStatuses(t *testing.T) {
	plain := "sk-unit-test-key-aaaaaaaaaaaa"
	hash := tokenhash.SumHex(plain)
	expired := time.Now().Add(-time.Hour)

	cases := []struct {
		name string
		rec  tokenstore.Record
		code string
	}{
		{"revoked", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusRevoked, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenRevoked},
		{"frozen", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusFrozen, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenFrozen},
		{"unknown", tokenstore.Record{TokenID: 1, TenantID: 1, Status: "disabled", TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenInvalid},
		{"expired", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, ExpireAt: &expired, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenExpired},
		{"tenant", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantDisabled}, httperr.CodeTenantInactive},
		{"ok", tokenstore.Record{TokenID: 9, TenantID: 8, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mem := tokenstore.NewMemory()
			mem.Put(hash, tc.rec)
			w := do(testRouter(mem), "Bearer "+plain)
			if tc.code == "" {
				if w.Code != http.StatusOK {
					t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
				}
				return
			}
			if w.Code != http.StatusUnauthorized || !contains(w.Body.String(), tc.code) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
