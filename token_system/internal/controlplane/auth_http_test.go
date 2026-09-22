package controlplane

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

type stubAuth struct {
	name     string
	password string
	ident    auth.Identity
}

func (s *stubAuth) Authenticate(_ context.Context, name, password string) (auth.Principal, error) {
	if name != s.name || password != s.password {
		return auth.Principal{}, auth.ErrInvalidCredentials
	}
	return auth.Principal{UserID: s.ident.User.ID, Name: s.ident.User.Name}, nil
}

func (s *stubAuth) CurrentUser(_ context.Context, userID int64) (auth.Identity, error) {
	if userID != s.ident.User.ID {
		return auth.Identity{}, auth.ErrInvalidCredentials
	}
	return s.ident, nil
}

func testCP(ident auth.Identity, password string) *gin.Engine {
	s := &Server{
		Auth: &stubAuth{
			name:     ident.User.Name,
			password: password,
			ident:    ident,
		},
		Sessions: auth.NewMemoryStore(time.Hour),
	}
	return s.Engine()
}

func doJSON(r *gin.Engine, method, path, body string, cookies []*http.Cookie) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	r.ServeHTTP(w, req)
	return w
}

func loginCookie(t *testing.T, r *gin.Engine, name, password string) []*http.Cookie {
	t.Helper()
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"`+name+`","password":"`+password+`"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", w.Code, w.Body.String())
	}
	res := w.Result()
	defer res.Body.Close()
	cks := res.Cookies()
	if len(cks) == 0 {
		t.Fatal("expected session cookie")
	}
	return cks
}

func TestLoginRejectsUnknownUserSameMessage(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"nope","password":"secret1"}`, nil)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "invalid credentials") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestMeAndForbiddenWrite(t *testing.T) {
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Roles:        []string{"ops_readonly"},
		Capabilities: []string{"channel.read", "route.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ident, "secret1")
	cks := loginCookie(t, r, "ops", "secret1")

	me := doJSON(r, http.MethodGet, "/api/v1/auth/me", "", cks)
	if me.Code != http.StatusOK {
		t.Fatalf("me status=%d body=%s", me.Code, me.Body.String())
	}
	var got auth.Identity
	if err := json.Unmarshal(me.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.User.Name != "ops" || !got.Has("channel.read") {
		t.Fatalf("me=%+v", got)
	}

	unauth := doJSON(r, http.MethodGet, "/api/v1/channels", "", nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth status=%d body=%s", unauth.Code, unauth.Body.String())
	}

	w := doJSON(r, http.MethodPost, "/api/v1/channels", `{"name":"x","base_url":"http://127.0.0.1:1","credential":"k"}`, cks)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "channel.write") {
		t.Fatalf("write status=%d body=%s", w.Code, w.Body.String())
	}

	iam := doJSON(r, http.MethodPost, "/api/v1/iam/users", `{"name":"x","password":"abcdef"}`, cks)
	if iam.Code != http.StatusForbidden || !strings.Contains(iam.Body.String(), "iam.write") {
		t.Fatalf("iam status=%d body=%s", iam.Code, iam.Body.String())
	}

	rl := doJSON(r, http.MethodPost, "/api/v1/rate-limits", `{"scope":"global","metric":"rpm","threshold":10}`, cks)
	if rl.Code != http.StatusForbidden || !strings.Contains(rl.Body.String(), "ratelimit.write") {
		t.Fatalf("ratelimit status=%d body=%s", rl.Code, rl.Body.String())
	}
	quota := doJSON(r, http.MethodPost, "/api/v1/quotas", `{"scope":"tenant","scope_id":1,"limit_value":10}`, cks)
	if quota.Code != http.StatusForbidden || !strings.Contains(quota.Body.String(), "quota.write") {
		t.Fatalf("quota status=%d body=%s", quota.Code, quota.Body.String())
	}
	usage := doJSON(r, http.MethodGet, "/api/v1/usage", "", cks)
	if usage.Code != http.StatusForbidden || !strings.Contains(usage.Body.String(), "usage.read") {
		t.Fatalf("usage status=%d body=%s", usage.Code, usage.Body.String())
	}
	health := doJSON(r, http.MethodGet, "/api/v1/health", "", cks)
	if health.Code != http.StatusForbidden || !strings.Contains(health.Body.String(), "health.read") {
		t.Fatalf("health status=%d body=%s", health.Code, health.Body.String())
	}
	audit := doJSON(r, http.MethodGet, "/api/v1/audit", "", cks)
	if audit.Code != http.StatusForbidden || !strings.Contains(audit.Body.String(), "audit.read") {
		t.Fatalf("audit status=%d body=%s", audit.Code, audit.Body.String())
	}
	pipe := doJSON(r, http.MethodGet, "/api/v1/metering/pipeline", "", cks)
	if pipe.Code != http.StatusForbidden || !strings.Contains(pipe.Body.String(), "metering.read") {
		t.Fatalf("pipeline status=%d body=%s", pipe.Code, pipe.Body.String())
	}
	replay := doJSON(r, http.MethodPost, "/api/v1/metering/replay", `{"request_id":"x"}`, cks)
	if replay.Code != http.StatusForbidden || !strings.Contains(replay.Body.String(), "metering.replay") {
		t.Fatalf("replay status=%d body=%s", replay.Code, replay.Body.String())
	}
	idp := doJSON(r, http.MethodPost, "/api/v1/iam/idps", `{"name":"x","type":"oidc","issuer":"http://127.0.0.1","client_id":"x","client_secret":"s"}`, cks)
	if idp.Code != http.StatusForbidden || !strings.Contains(idp.Body.String(), "iam.idp.write") {
		t.Fatalf("idp status=%d body=%s", idp.Code, idp.Body.String())
	}
}

func TestAuthMethodsIsPublic(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	w := doJSON(r, http.MethodGet, "/api/v1/auth/methods", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "local_enabled") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestLoginSuccessSetsHttpOnlyCookie(t *testing.T) {
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "admin"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"iam.write"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ident, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"admin","password":"secret1"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	found := false
	for _, ck := range w.Result().Cookies() {
		if ck.Name == sessionCookie && ck.HttpOnly && ck.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("cookie=%v", w.Result().Cookies())
	}
}
