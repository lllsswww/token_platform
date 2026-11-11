package controlplane

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"

	_ "github.com/go-sql-driver/mysql"
)

func TestRequestIDOnEveryResponse(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")

	w := doJSON(r, http.MethodGet, "/api/v1/auth/me", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", w.Code)
	}
	rid := w.Header().Get("X-Request-Id")
	if rid == "" {
		t.Fatal("missing X-Request-Id header")
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if msg, ok := body["error"].(string); !ok || msg == "" {
		t.Fatalf("error must stay a string: %v", body)
	}
	if body["request_id"] != rid {
		t.Fatalf("body request_id=%v header=%s", body["request_id"], rid)
	}

	// A well-formed upstream id is kept; a malformed one is replaced.
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("X-Request-Id", "upstream-req-0001")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-Id"); got != "upstream-req-0001" {
		t.Fatalf("upstream id not kept: %q", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("X-Request-Id", "bad id with spaces")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-Id"); got == "" || strings.Contains(got, " ") {
		t.Fatalf("bad id not replaced: %q", got)
	}

	// Preflight and unknown paths carry it too.
	req = httptest.NewRequest(http.MethodOptions, "/api/v1/anything", nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Header().Get("X-Request-Id") == "" {
		t.Fatal("preflight response has no X-Request-Id")
	}
	if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "X-Audit-Reason") {
		t.Fatal("X-Audit-Reason must be an allowed CORS header")
	}
}

func TestFailCodeKeepsDeliberateMessageAndFailHidesInternals(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	_ = r
	e := newErrEngine()
	w := httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/leak", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d", w.Code)
	}
	if strings.Contains(w.Body.String(), "dial tcp") || strings.Contains(w.Body.String(), "Error 1062") {
		t.Fatalf("leaked: %s", w.Body.String())
	}
	var got map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got["code"] != "INTERNAL_ERROR" || got["request_id"] == "" || got["request_id"] == nil {
		t.Fatalf("body=%v", got)
	}

	w = httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/deliberate", nil))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "inventory is not configured") ||
		!strings.Contains(w.Body.String(), "INVENTORY_NOT_CONFIGURED") {
		t.Fatalf("deliberate 503 changed: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/notfound500", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "Error 1062") {
		t.Fatalf("notFoundOr500 leaked: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "nil map") ||
		w.Header().Get("X-Request-Id") == "" {
		t.Fatalf("panic response: %d %s", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/bad", nil))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "name is required") {
		t.Fatalf("4xx text must be kept: %d %s", w.Code, w.Body.String())
	}
}

// deadStore points at a closed port, so every query fails with a driver error
// that mentions "dial tcp".
func deadStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := sql.Open("mysql", "nobody:nopass@tcp(127.0.0.1:1)/nodb?timeout=150ms&readTimeout=150ms&writeTimeout=150ms")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &store.Store{DB: db}
}

var capPattern = regexp.MustCompile(`require(?:Cap|Any)\(([^)]*)\)`)
var capLit = regexp.MustCompile(`"([a-z_]+(?:\.[a-z_]+)+)"`)

func capsInServerSource(t *testing.T) []string {
	t.Helper()
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []string
	for _, m := range capPattern.FindAllStringSubmatch(string(src), -1) {
		for _, l := range capLit.FindAllStringSubmatch(m[1], -1) {
			if !seen[l[1]] {
				seen[l[1]] = true
				out = append(out, l[1])
			}
		}
	}
	if len(out) < 50 {
		t.Fatalf("expected many capabilities, found %d", len(out))
	}
	return out
}

var leakWords = []string{"sql:", "error 1062", "dial tcp", "connectex", "connection refused", "mysql", "127.0.0.1", "nil pointer", "runtime error", "goroutine"}

// Every route is called with a platform identity that holds every capability and
// a database that is down. Whatever answers with 5xx must not leak the cause.
func TestNo5xxResponseLeaksInternals(t *testing.T) {
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root"},
		Roles:        []string{"platform_admin"},
		Capabilities: capsInServerSource(t),
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    deadStore(t),
	}
	r := s.Engine()
	cks := loginCookie(t, r, "root", "secret1")

	paramRe := regexp.MustCompile(`:[A-Za-z_]+`)
	seen5xx := 0
	for _, rt := range r.Routes() {
		if strings.HasPrefix(rt.Path, "/internal/oidc-test") || rt.Path == "/api/v1/auth/logout" {
			continue
		}
		path := paramRe.ReplaceAllString(rt.Path, "1")
		body := ""
		if rt.Method != http.MethodGet && rt.Method != http.MethodDelete {
			body = `{}`
		}
		w := doJSON(r, rt.Method, path, body, cks)
		if w.Header().Get("X-Request-Id") == "" {
			t.Errorf("%s %s: no X-Request-Id", rt.Method, rt.Path)
		}
		if w.Code < 500 {
			continue
		}
		seen5xx++
		low := strings.ToLower(w.Body.String())
		for _, word := range leakWords {
			if strings.Contains(low, word) {
				t.Errorf("%s %s -> %d leaks %q: %s", rt.Method, rt.Path, w.Code, word, w.Body.String())
			}
		}
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			if rt.Path != "/readyz" {
				t.Errorf("%s %s -> %d body is not JSON: %s", rt.Method, rt.Path, w.Code, w.Body.String())
			}
			continue
		}
		if rid, _ := got["request_id"].(string); rid == "" || rid != w.Header().Get("X-Request-Id") {
			if rt.Path != "/readyz" {
				t.Errorf("%s %s -> %d request_id=%v header=%s", rt.Method, rt.Path, w.Code, got["request_id"], w.Header().Get("X-Request-Id"))
			}
		}
		if _, ok := got["error"].(string); !ok && rt.Path != "/readyz" {
			t.Errorf("%s %s -> %d error is not a string: %s", rt.Method, rt.Path, w.Code, w.Body.String())
		}
	}
	if seen5xx < 20 {
		t.Fatalf("only %d routes answered 5xx; the sweep is not exercising the handlers", seen5xx)
	}
	t.Logf("checked %d 5xx responses", seen5xx)
}
