package auth

import (
	"context"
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
	return testRouterOpts(tokens, Options{})
}

func testRouterOpts(tokens tokenstore.Store, opts Options) *gin.Engine {
	r := gin.New()
	r.GET("/x", func(c *gin.Context) {
		c.Header("X-Request-Id", "rid-1")
		c.Set("gw_request_id", "rid-1")
		c.Next()
	}, MiddlewareOpts(tokens, nil, opts), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r
}

func do(r *gin.Engine, authHeader string) *httptest.ResponseRecorder {
	return doIP(r, authHeader, "", "")
}

func doIP(r *gin.Engine, authHeader, remote, xff string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	if remote != "" {
		req.RemoteAddr = remote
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
	future := time.Now().Add(time.Hour)
	pastGrace := time.Now().Add(-time.Minute)

	cases := []struct {
		name string
		rec  tokenstore.Record
		code string
		http int
	}{
		{"revoked", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusRevoked, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenRevoked, http.StatusUnauthorized},
		{"frozen", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusFrozen, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenFrozen, http.StatusUnauthorized},
		{"status-expired", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusExpired, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenExpired, http.StatusUnauthorized},
		{"unknown", tokenstore.Record{TokenID: 1, TenantID: 1, Status: "disabled", TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenInvalid, http.StatusUnauthorized},
		{"expired", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, ExpireAt: &expired, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenExpired, http.StatusUnauthorized},
		{"tenant", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantDisabled}, httperr.CodeTenantInactive, http.StatusUnauthorized},
		{"suspended", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantSuspended, TenantReason: "arrears"}, httperr.CodeTenantInactive, http.StatusUnauthorized},
		{"grace", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantGracePeriod}, "", http.StatusOK},
		{"pending", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusPending, TenantStatus: tokenstore.TenantActive}, "", http.StatusOK},
		{"rotating", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusRotating, RotateExpireAt: &future, TenantStatus: tokenstore.TenantActive}, "", http.StatusOK},
		{"rotating-ended", tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusRotating, RotateExpireAt: &pastGrace, TenantStatus: tokenstore.TenantActive}, httperr.CodeTokenRevoked, http.StatusUnauthorized},
		{"ok", tokenstore.Record{TokenID: 9, TenantID: 8, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive}, "", http.StatusOK},
		{"password-pending", tokenstore.Record{TokenID: 9, TenantID: 8, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive, PasswordPending: true}, httperr.CodePasswordChangeRequired, http.StatusUnauthorized},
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
			if w.Code != tc.http || !contains(w.Body.String(), tc.code) {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
		})
	}
}

func TestAuthPendingDenied(t *testing.T) {
	plain := "sk-unit-test-key-bbbbbbbbbbbb"
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(plain), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusPending, TenantStatus: tokenstore.TenantActive,
	})
	w := do(testRouterOpts(mem, Options{DenyPending: true}), "Bearer "+plain)
	if w.Code != http.StatusUnauthorized || !contains(w.Body.String(), httperr.CodeTokenPendingLimit) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAuthBlacklistBeforeCache(t *testing.T) {
	plain := "sk-unit-test-key-cccccccccccc"
	hash := tokenhash.SumHex(plain)
	mem := tokenstore.NewMemory()
	mem.Put(hash, tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	_ = mem.MarkBlacklisted(context.Background(), hash, "", 0)
	w := do(testRouterOpts(mem, Options{Blacklist: mem}), "Bearer "+plain)
	if w.Code != http.StatusForbidden || !contains(w.Body.String(), httperr.CodeBlacklisted) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAuthPrefixBlacklist(t *testing.T) {
	plain := "sk-unit-test-key-dddddddddddd"
	prefix := tokenhash.PrefixOf(plain)
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(plain), tokenstore.Record{TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive})
	_ = mem.MarkBlacklisted(context.Background(), "", prefix, 0)
	w := do(testRouterOpts(mem, Options{Blacklist: mem}), "Bearer "+plain)
	if w.Code != http.StatusForbidden || !contains(w.Body.String(), httperr.CodeBlacklisted) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAuthCIDR(t *testing.T) {
	plain := "sk-unit-test-key-eeeeeeeeeeee"
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(plain), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
		CIDRs: []string{"10.0.0.0/8"},
	})
	r := testRouterOpts(mem, Options{ClientIPSource: "xff"})
	denied := doIP(r, "Bearer "+plain, "192.0.2.1:1234", "203.0.113.9")
	if denied.Code != http.StatusForbidden || !contains(denied.Body.String(), httperr.CodeIPNotAllowed) {
		t.Fatalf("denied status=%d body=%s", denied.Code, denied.Body.String())
	}
	ok := doIP(r, "Bearer "+plain, "192.0.2.1:1234", "10.1.2.3")
	if ok.Code != http.StatusOK {
		t.Fatalf("allow status=%d body=%s", ok.Code, ok.Body.String())
	}
	empty := tokenstore.NewMemory()
	empty.Put(tokenhash.SumHex(plain), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
	})
	anyIP := doIP(testRouter(empty), "Bearer "+plain, "192.0.2.1:1234", "203.0.113.9")
	if anyIP.Code != http.StatusOK {
		t.Fatalf("empty cidr should allow, status=%d body=%s", anyIP.Code, anyIP.Body.String())
	}
}

func TestAuthIPBlacklistBeforeAllowlist(t *testing.T) {
	plain := "sk-unit-test-key-gggggggggggg"
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(plain), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
		CIDRs: []string{"10.0.0.0/8"},
	})
	bl := FuncIPBlacklist(func(_ context.Context, ip string) bool {
		return ip == "10.1.2.3"
	})
	r := testRouterOpts(mem, Options{ClientIPSource: "xff", IPBlacklist: bl})
	// Would pass per-key allowlist, but global IP blacklist wins (先黑后白).
	w := doIP(r, "Bearer "+plain, "192.0.2.1:1234", "10.1.2.3")
	if w.Code != http.StatusForbidden || !contains(w.Body.String(), httperr.CodeBlacklisted) {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	ok := doIP(r, "Bearer "+plain, "192.0.2.1:1234", "10.9.8.7")
	if ok.Code != http.StatusOK {
		t.Fatalf("non-blacklisted allowlist hit status=%d body=%s", ok.Code, ok.Body.String())
	}
}

func TestAuthClientIPRemoteNotXFF(t *testing.T) {
	plain := "sk-unit-test-key-ffffffffffff"
	mem := tokenstore.NewMemory()
	mem.Put(tokenhash.SumHex(plain), tokenstore.Record{
		TokenID: 1, TenantID: 1, Status: tokenstore.StatusActive, TenantStatus: tokenstore.TenantActive,
		CIDRs: []string{"10.0.0.0/8"},
	})
	r := testRouterOpts(mem, Options{ClientIPSource: "remote"})
	w := doIP(r, "Bearer "+plain, "10.9.8.7:9999", "203.0.113.9")
	if w.Code != http.StatusOK {
		t.Fatalf("remote source should use RemoteAddr, status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestParseCIDRs(t *testing.T) {
	out, err := ParseCIDRs([]string{"10.0.0.1", " 10.1.0.0/16 ", "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0] != "10.0.0.1/32" {
		t.Fatalf("got %#v", out)
	}
	if _, err := ParseCIDRs([]string{"not-an-ip"}); err == nil {
		t.Fatal("expected invalid cidr")
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
