package controlplane

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func secServer(mut func(s *Server)) *gin.Engine {
	s := &Server{
		Auth: &stubAuth{
			name:     "admin",
			password: "secret1",
			ident: auth.Identity{
				User:         auth.UserInfo{ID: 3, Name: "admin"},
				Roles:        []string{"platform_admin"},
				Capabilities: []string{"iam.write"},
				DataScope:    auth.DataScope{Type: "platform"},
			},
		},
		Sessions: auth.NewMemoryStore(time.Hour),
	}
	if mut != nil {
		mut(s)
	}
	return s.Engine()
}

type reqOpt func(r *http.Request)

func do(r *gin.Engine, method, path, body string, opts ...reqOpt) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, o := range opts {
		o(req)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func withHeader(k, v string) reqOpt { return func(r *http.Request) { r.Header.Set(k, v) } }
func withHost(h string) reqOpt      { return func(r *http.Request) { r.Host = h } }

const secLoginBody = `{"name":"admin","password":"secret1","entry":"console"}`

func TestCORSEchoesOnlyListedOrigins(t *testing.T) {
	r := secServer(nil)

	w := do(r, http.MethodGet, "/healthz", "", withHeader("Origin", "http://localhost:5173"))
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
		t.Fatalf("listed origin not echoed: %q", got)
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("listed origin must get credentials")
	}
	if !strings.Contains(w.Header().Get("Vary"), "Origin") {
		t.Fatalf("Vary: Origin missing: %q", w.Header().Get("Vary"))
	}

	w = do(r, http.MethodGet, "/healthz", "", withHeader("Origin", "https://evil.example"))
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unlisted origin got ACAO %q (must be absent, never *)", got)
	}
	if w.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("unlisted origin must not get credentials")
	}

	w = do(r, http.MethodGet, "/healthz", "")
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("no Origin must not produce ACAO, got %q", w.Header().Get("Access-Control-Allow-Origin"))
	}

	// Preflight from an unlisted origin: 204 but no allow-origin, so the browser blocks it.
	w = do(r, http.MethodOptions, "/api/v1/tenants", "", withHeader("Origin", "https://evil.example"),
		withHeader("Access-Control-Request-Method", "POST"))
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("preflight: %d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
	w = do(r, http.MethodOptions, "/api/v1/tenants", "", withHeader("Origin", "http://127.0.0.1:5173"))
	if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "http://127.0.0.1:5173" {
		t.Fatalf("preflight listed: %d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestCORSConfiguredList(t *testing.T) {
	r := secServer(func(s *Server) {
		s.AllowedOrigins = ParseAllowedOrigins("https://console.example.com/, https://portal.example.com")
		s.PublicBase = "https://api.example.com"
	})
	for origin, want := range map[string]bool{
		"https://console.example.com": true,
		"https://portal.example.com":  true,
		"https://api.example.com":     true,  // PublicBase
		"http://127.0.0.1:5173":       false, // dev default no longer applies once configured
		"https://evil.example":        false,
	} {
		got := do(r, http.MethodGet, "/healthz", "", withHeader("Origin", origin)).Header().Get("Access-Control-Allow-Origin")
		if want && got != origin || !want && got != "" {
			t.Errorf("origin %s: ACAO=%q want listed=%v", origin, got, want)
		}
	}

	// An empty (non-nil) list means nobody is allowed cross-origin.
	none := secServer(func(s *Server) { s.AllowedOrigins = ParseAllowedOrigins("") })
	if got := do(none, http.MethodGet, "/healthz", "", withHeader("Origin", "http://localhost:5173")).Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("empty list still echoes: %q", got)
	}
}

func TestParseAllowedOrigins(t *testing.T) {
	got := ParseAllowedOrigins(" HTTPS://A.example.com/ , http://b.example:8080/path, ftp://x, notaurl, ,")
	want := []string{"https://a.example.com", "http://b.example:8080"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := ParseAllowedOrigins(""); got == nil || len(got) != 0 {
		t.Fatalf("empty input must give empty non-nil slice, got %#v", got)
	}
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("body is not JSON: %s", w.Body.String())
	}
	return m
}

func TestWritesRejectForeignOrigin(t *testing.T) {
	r := secServer(nil)

	w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody, withHeader("Origin", "https://evil.example"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("foreign Origin status=%d body=%s", w.Code, w.Body.String())
	}
	body := decodeBody(t, w)
	if body["code"] != "CSRF_ORIGIN_DENIED" || body["request_id"] == "" || body["error"] == "" {
		t.Fatalf("body=%v", body)
	}
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie && ck.Value != "" {
			t.Fatal("a rejected request must not create a session")
		}
	}

	// Origin "null" (sandboxed frames, some redirects) is not trusted either.
	if w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody, withHeader("Origin", "null")); w.Code != http.StatusForbidden {
		t.Fatalf("Origin null status=%d", w.Code)
	}

	// Referer is checked when Origin is absent.
	if w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody, withHeader("Referer", "https://evil.example/page")); w.Code != http.StatusForbidden {
		t.Fatalf("foreign Referer status=%d", w.Code)
	}

	// PUT and DELETE are covered as well; the rejection comes before routing and auth.
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		w := do(r, m, "/api/v1/tenants/1", `{}`, withHeader("Origin", "https://evil.example"))
		if w.Code != http.StatusForbidden || decodeBody(t, w)["code"] != "CSRF_ORIGIN_DENIED" {
			t.Fatalf("%s status=%d body=%s", m, w.Code, w.Body.String())
		}
	}
}

func TestWritesAllowSameOriginListedOrNoOrigin(t *testing.T) {
	r := secServer(func(s *Server) {
		s.AllowedOrigins = ParseAllowedOrigins("https://console.example.com")
	})
	ok := func(name string, opts ...reqOpt) {
		t.Helper()
		if w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody, opts...); w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", name, w.Code, w.Body.String())
		}
	}
	ok("no Origin, no Referer (curl, gateway)")
	ok("listed origin", withHeader("Origin", "https://console.example.com"))
	ok("listed referer", withHeader("Referer", "https://console.example.com/login?x=1"))
	ok("same origin by Host", withHost("cp.internal:8081"), withHeader("Origin", "http://cp.internal:8081"))

	// GET with a foreign Origin is not a write; it is left to CORS (no ACAO, so unreadable).
	if w := do(r, http.MethodGet, "/healthz", "", withHeader("Origin", "https://evil.example")); w.Code != http.StatusOK {
		t.Fatalf("GET status=%d", w.Code)
	}
}

func TestViteDevProxyStillWorks(t *testing.T) {
	// Vite proxies /api to :8081 without changeOrigin, so the controlplane sees
	// Origin and Host both equal to the browser's 127.0.0.1:5173.
	r := secServer(nil)
	for _, host := range []string{"127.0.0.1:5173", "localhost:5173"} {
		w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody,
			withHost(host), withHeader("Origin", "http://"+host))
		if w.Code != http.StatusOK {
			t.Fatalf("%s login status=%d body=%s", host, w.Code, w.Body.String())
		}
	}
	// Direct browser call to :8081 from the dev page also passes (listed origin).
	w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody, withHeader("Origin", "http://localhost:5173"))
	if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("direct dev call: %d ACAO=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
	}
}

func TestCallbacksAreExemptFromOriginCheck(t *testing.T) {
	r := secServer(nil)
	for _, p := range []string{
		"/api/v1/auth/sso/callback",
		"/api/v1/kyc/face/callback",
		"/api/v1/payments/callback",
		"/api/v1/payments/callback/alipay",
		"/agent/v1/heartbeat",
		"/agent/v1/tasks/claim",
	} {
		w := do(r, http.MethodPost, p, `{}`, withHeader("Origin", "https://idp.example"))
		if w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "CSRF_ORIGIN_DENIED") {
			t.Errorf("%s must be exempt, got %s", p, w.Body.String())
		}
	}
	// A look-alike path is not exempt.
	w := do(r, http.MethodPost, "/api/v1/payments/callbackx", `{}`, withHeader("Origin", "https://idp.example"))
	if w.Code != http.StatusForbidden {
		t.Fatalf("look-alike path status=%d", w.Code)
	}
	w = do(r, http.MethodPost, "/agent/v1x", `{}`, withHeader("Origin", "https://idp.example"))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "CSRF_ORIGIN_DENIED") {
		t.Fatalf("agent look-alike status=%d %s", w.Code, w.Body.String())
	}
}

func sessionCookieOf(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie {
			return ck
		}
	}
	t.Fatal("no session cookie in response")
	return nil
}

func TestSessionCookieSecureFollowsPublicBase(t *testing.T) {
	cases := []struct {
		base   string
		secure bool
	}{
		{"https://cp.example.com", true},
		{"HTTPS://cp.example.com/", true},
		{"http://cp.example.com", false},
		{"http://127.0.0.1:8081", false},
		{"", false}, // no PublicBase and plain HTTP request
	}
	for _, tc := range cases {
		r := secServer(func(s *Server) { s.PublicBase = tc.base })
		w := do(r, http.MethodPost, "/api/v1/auth/login", secLoginBody)
		ck := sessionCookieOf(t, w)
		if ck.Secure != tc.secure {
			t.Errorf("PublicBase=%q: login cookie Secure=%v want %v", tc.base, ck.Secure, tc.secure)
		}
		if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
			t.Errorf("PublicBase=%q: HttpOnly/SameSite regressed: %+v", tc.base, ck)
		}
		out := do(r, http.MethodPost, "/api/v1/auth/logout", "")
		if clr := sessionCookieOf(t, out); clr.Secure != tc.secure || clr.MaxAge >= 0 {
			t.Errorf("PublicBase=%q: clearing cookie Secure=%v MaxAge=%d", tc.base, clr.Secure, clr.MaxAge)
		}
	}

	// Without PublicBase the request's own TLS decides.
	s := &Server{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "https://cp.example.com/", nil)
	if c.Request.TLS == nil {
		t.Skip("httptest did not mark the https request as TLS")
	}
	if !s.cookieSecure(c) {
		t.Fatal("TLS request without PublicBase must be Secure")
	}
}

func TestLandCookieSecureFollowsPublicBase(t *testing.T) {
	for base, want := range map[string]bool{"https://cp.example.com": true, "http://cp.example.com": false} {
		s := &Server{PublicBase: base}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
		s.setLandCookie(c)
		cks := w.Result().Cookies()
		if len(cks) != 1 || cks[0].Name != landCookie || cks[0].Secure != want || cks[0].HttpOnly {
			t.Fatalf("base=%s cookie=%+v", base, cks)
		}
	}
}

func TestHealthzReportsSessionStore(t *testing.T) {
	cases := []struct {
		name   string
		store  auth.SessionStore
		kind   string
		shared bool
	}{
		{"memory", auth.NewMemoryStore(time.Hour), "memory", false},
		{"redis", auth.NewRedisStore(redis.NewClient(&redis.Options{Addr: "127.0.0.1:1"}), time.Hour), "redis", true},
		{"none", nil, "none", false},
	}
	for _, tc := range cases {
		r := (&Server{Sessions: tc.store}).Engine()
		w := do(r, http.MethodGet, "/healthz", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d", tc.name, w.Code)
		}
		body := decodeBody(t, w)
		if body["ok"] != true || body["session_store"] != tc.kind || body["sessions_shared"] != tc.shared {
			t.Errorf("%s: body=%v", tc.name, body)
		}
	}
}
