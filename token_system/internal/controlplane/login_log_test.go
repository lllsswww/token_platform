package controlplane

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
)

func loginLogServer(ident auth.Identity, password string) (*Server, func() []store.LoginLogRow) {
	var mu sync.Mutex
	var rows []store.LoginLogRow
	s := &Server{
		Auth:     &stubAuth{name: ident.User.Name, password: password, ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
	}
	s.loginLogHook = func(r store.LoginLogRow) {
		mu.Lock()
		rows = append(rows, r)
		mu.Unlock()
	}
	return s, func() []store.LoginLogRow {
		mu.Lock()
		defer mu.Unlock()
		return append([]store.LoginLogRow(nil), rows...)
	}
}

func TestLoginLogRecordsSuccessAndFailure(t *testing.T) {
	ident := auth.Identity{
		User:      auth.UserInfo{ID: 7, Name: "ops"},
		Roles:     []string{"platform_admin"},
		DataScope: auth.DataScope{Type: "platform"},
	}
	s, got := loginLogServer(ident, "secret1")
	r := s.Engine()

	bad := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"ops","password":"nope","entry":"console"}`, nil)
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("bad password status=%d", bad.Code)
	}
	ok := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"ops","password":"secret1","entry":"console"}`, nil)
	if ok.Code != http.StatusOK {
		t.Fatalf("login status=%d body=%s", ok.Code, ok.Body.String())
	}
	wrongEntry := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"ops","password":"secret1","entry":"portal"}`, nil)
	if wrongEntry.Code != http.StatusForbidden {
		t.Fatalf("wrong entry status=%d", wrongEntry.Code)
	}

	rows := got()
	if len(rows) != 3 {
		t.Fatalf("want 3 records, got %d: %+v", len(rows), rows)
	}
	if f := rows[0]; f.Result != "fail" || f.Reason != "bad_credentials" || f.Method != "password" || f.Entry != "console" || f.LoginName != "ops" {
		t.Fatalf("failed attempt record: %+v", f)
	}
	if o := rows[1]; o.Result != "ok" || o.UserID != 7 || o.Entry != "console" || o.Method != "password" || o.Reason != "" {
		t.Fatalf("success record: %+v", o)
	}
	if w := rows[2]; w.Result != "fail" || w.Reason != "WRONG_ENTRY" || w.UserID != 7 || w.Entry != "portal" {
		t.Fatalf("wrong entry record: %+v", w)
	}
	for _, row := range rows {
		if strings.Contains(row.LoginName, "secret1") || row.RequestID == "" {
			t.Fatalf("record must carry the request id and never a password: %+v", row)
		}
	}
}

func TestLoginLogRecordsLDAPByIdentity(t *testing.T) {
	ident := auth.Identity{
		User:      auth.UserInfo{ID: 9, Name: "dir"},
		Roles:     []string{"ops"},
		DataScope: auth.DataScope{Type: "platform"},
		IdP:       "ldap",
	}
	s, got := loginLogServer(ident, "secret1")
	w := doJSON(s.Engine(), http.MethodPost, "/api/v1/auth/login", `{"name":"dir","password":"secret1","entry":"console"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	rows := got()
	if len(rows) != 1 || rows[0].Method != "ldap" {
		t.Fatalf("records: %+v", rows)
	}
}

func TestLoginLogMustNotChangeTheResponse(t *testing.T) {
	ident := auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}, DataScope: auth.DataScope{Type: "platform"}}
	r := testCP(ident, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/login", `{"name":"admin","password":"secret1","entry":"console"}`, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var got auth.Identity
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.User.Name != "admin" {
		t.Fatalf("body=%s err=%v", w.Body.String(), err)
	}
}

func TestLoginLogEndpointsNeedLoginAndCapability(t *testing.T) {
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Capabilities: []string{"channel.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ident, "secret1")
	if w := doJSON(r, http.MethodGet, "/api/v1/auth/login-log", "", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("self log without login: %d", w.Code)
	}
	cks := loginCookie(t, r, "ops", "secret1")
	if w := doJSON(r, http.MethodGet, "/api/v1/iam/login-log", "", cks); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "audit.read") {
		t.Fatalf("staff log without audit.read: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/v1/iam/users/2/reset-password", "/api/v1/iam/users/2/force-logout"} {
		if w := doJSON(r, http.MethodPost, path, `{}`, cks); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "iam.write") {
			t.Fatalf("%s without iam.write: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestRegisterAgreementIsOffByDefault(t *testing.T) {
	s := &Server{Sessions: auth.NewMemoryStore(time.Hour)}
	// No agreement configured: the body is not looked at and the request goes on as before.
	w := doJSON(s.Engine(), http.MethodPost, "/api/v1/auth/register", `{"display_name":"a","email":"a@example.com","password":"abcdef"}`, nil)
	if strings.Contains(w.Body.String(), "AGREEMENT") {
		t.Fatalf("agreement must not be asked for when off: %d %s", w.Code, w.Body.String())
	}
	m := doJSON(s.Engine(), http.MethodGet, "/api/v1/auth/methods", "", nil)
	if strings.Contains(m.Body.String(), "agreement") {
		t.Fatalf("methods must not mention an agreement when off: %s", m.Body.String())
	}
}

func TestRegisterAgreementRequiredWhenOn(t *testing.T) {
	s := &Server{Sessions: auth.NewMemoryStore(time.Hour), AgreementVersion: "2026-12", AgreementURL: "/terms"}
	r := s.Engine()
	cases := []struct {
		name, body, code string
		status           int
	}{
		{"no flag", `{"display_name":"a","email":"a@example.com","password":"abcdef"}`, "AGREEMENT_REQUIRED", http.StatusBadRequest},
		{"false", `{"display_name":"a","email":"a@example.com","password":"abcdef","agree":false}`, "AGREEMENT_REQUIRED", http.StatusBadRequest},
		{"phone path", `{"phone":"13800138000","code":"123456","password":"abcdef","password_confirm":"abcdef"}`, "AGREEMENT_REQUIRED", http.StatusBadRequest},
		{"stale page", `{"display_name":"a","email":"a@example.com","password":"abcdef","agree":true,"agreement_version":"2025-01"}`, "AGREEMENT_CHANGED", http.StatusConflict},
	}
	for _, tc := range cases {
		w := doJSON(r, http.MethodPost, "/api/v1/auth/register", tc.body, nil)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.code) {
			t.Fatalf("%s: status=%d body=%s", tc.name, w.Code, w.Body.String())
		}
	}
	// Agreed with the current version: the gate lets it through to the next check
	// (no store here, so the portal answers unavailable).
	w := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"display_name":"a","email":"a@example.com","password":"abcdef","agree":true,"agreement_version":"2026-12"}`, nil)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "PORTAL_UNAVAILABLE") {
		t.Fatalf("agreed request: status=%d body=%s", w.Code, w.Body.String())
	}
	m := doJSON(r, http.MethodGet, "/api/v1/auth/methods", "", nil)
	var body struct {
		Agreement *auth.Agreement `json:"agreement"`
	}
	if err := json.Unmarshal(m.Body.Bytes(), &body); err != nil || body.Agreement == nil || body.Agreement.Version != "2026-12" || body.Agreement.URL != "/terms" {
		t.Fatalf("methods agreement: %s err=%v", m.Body.String(), err)
	}
}

func TestForgotPasswordRejectsBadInputWithoutTouchingAnything(t *testing.T) {
	s := &Server{Sessions: auth.NewMemoryStore(time.Hour)}
	r := s.Engine()
	if w := doJSON(r, http.MethodPost, "/api/v1/auth/password/forgot", `{"email":"nope"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("bad email: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(r, http.MethodPost, "/api/v1/auth/password/reset", `{"token":"x","new_password":"abc"}`, nil); w.Code != http.StatusBadRequest {
		t.Fatalf("short password: %d %s", w.Code, w.Body.String())
	}
	if w := doJSON(r, http.MethodPost, "/api/v1/auth/password/reset", `{"new_password":"abcdef"}`, nil); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: %d %s", w.Code, w.Body.String())
	}
}

func TestTempPasswordPassesTheRules(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		p, err := newTempPassword()
		if err != nil {
			t.Fatal(err)
		}
		if err := auth.CheckPassword(p); err != nil || len(p) != 12 {
			t.Fatalf("temp password %q: %v", p, err)
		}
		if seen[p] {
			t.Fatalf("temp password repeated: %q", p)
		}
		seen[p] = true
	}
}

func TestHasTenantBinding(t *testing.T) {
	if hasTenantBinding(nil) || hasTenantBinding([]store.TenantBinding{{TenantID: 0}}) {
		t.Fatal("no tenant binding expected")
	}
	if !hasTenantBinding([]store.TenantBinding{{TenantID: 3, RoleCode: "tenant_user"}}) {
		t.Fatal("tenant binding expected")
	}
}
