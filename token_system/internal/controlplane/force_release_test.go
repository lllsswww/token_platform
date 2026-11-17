package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"token_system/internal/auth"
)

func TestForceReleaseRoutesArePlatformOnly(t *testing.T) {
	tid := int64(9)
	tenant := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(tenant, "secret1")
	cks := loginEntry(t, r, tenant.User.Name, "secret1", "portal")
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/provisioning/j1/force-release"},
		{http.MethodPost, "/api/v1/provisioning/j1/force-release"},
		{http.MethodGet, "/api/v1/resources/i1/force-release"},
		{http.MethodPost, "/api/v1/resources/i1/force-release"},
	} {
		w := doJSON(r, call.method, call.path, `{"confirm":"j1","reason":"供应商回调丢失，资源长期占用"}`, cks)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "platform session required") {
			t.Fatalf("%s %s: %d %s", call.method, call.path, w.Code, w.Body.String())
		}
	}
}

func TestForceReleaseNeedsItsOwnCapability(t *testing.T) {
	ops := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read", "provisioning.retry", "provisioning.release"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ops, "secret1")
	cks := loginCookie(t, r, "ops", "secret1")
	for _, call := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/provisioning/j1/force-release"},
		{http.MethodPost, "/api/v1/provisioning/j1/force-release"},
		{http.MethodGet, "/api/v1/resources/i1/force-release"},
		{http.MethodPost, "/api/v1/resources/i1/force-release"},
	} {
		w := doJSON(r, call.method, call.path, `{}`, cks)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "resource.force_release") {
			t.Fatalf("%s %s: %d %s", call.method, call.path, w.Code, w.Body.String())
		}
	}
}

// The password re-check is not behind the REAUTH_ENFORCE switch for force release.
func TestForceReleaseAlwaysNeedsAFreshPassword(t *testing.T) {
	ops := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ops, "secret1")
	cks := loginCookie(t, r, "ops", "secret1")
	for _, path := range []string{"/api/v1/provisioning/j1/force-release", "/api/v1/resources/i1/force-release"} {
		w := doJSON(r, http.MethodPost, path, `{"confirm":"j1","reason":"供应商回调丢失，资源长期占用"}`, cks)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "REAUTH_REQUIRED") {
			t.Fatalf("POST %s without reauth: %d %s", path, w.Code, w.Body.String())
		}
	}
	// the preview is read-only and needs no password
	if w := doJSON(r, http.MethodGet, "/api/v1/provisioning/j1/force-release", "", cks); w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "REAUTH_REQUIRED") {
		t.Fatalf("preview must not ask for a password: %d %s", w.Code, w.Body.String())
	}
}

// An OIDC account has no password, so it gets a plain explanation, not "wrong password".
func TestReauthExplainsSSOOnlyAccounts(t *testing.T) {
	sso := auth.Identity{
		User:         auth.UserInfo{ID: 7, Name: "sso-ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "platform"},
		IdP:          "oidc",
	}
	r := testCP(sso, "secret1")
	cks := loginCookie(t, r, "sso-ops", "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/reauth", `{"password":"anything"}`, cks)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "REAUTH_SSO_ONLY") {
		t.Fatalf("sso reauth: %d %s", w.Code, w.Body.String())
	}
}

// The reason is mandatory on every call, with REAUTH_ENFORCE off as well.
func TestForceReleaseAlwaysAsksForAReason(t *testing.T) {
	ops := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read", "resource.force_release"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ops, "secret1")
	cks := loginCookie(t, r, "ops", "secret1")
	if w := doJSON(r, http.MethodPost, "/api/v1/auth/reauth", `{"password":"secret1"}`, cks); w.Code != http.StatusOK {
		t.Fatalf("reauth: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/v1/provisioning/j1/force-release", "/api/v1/resources/i1/force-release"} {
		for _, body := range []string{`{"confirm":"j1"}`, `{"confirm":"j1","reason":"太短"}`} {
			w := doJSON(r, http.MethodPost, path, body, cks)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "REASON_REQUIRED") {
				t.Fatalf("POST %s %s: %d %s", path, body, w.Code, w.Body.String())
			}
		}
		// with a reason it gets as far as the catalog, which this server has none of
		w := doJSON(r, http.MethodPost, path, `{"confirm":"j1","reason":"供应商回调丢失，资源长期占用"}`, cks)
		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("POST %s: %d %s", path, w.Code, w.Body.String())
		}
	}
}
