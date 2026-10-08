package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"token_system/internal/auth"
)

func TestCreateSubAccountRequiresMainAccount(t *testing.T) {
	tid := int64(9)
	sub := auth.Identity{
		User:         auth.UserInfo{ID: 8, Name: "staff@example.com"},
		Roles:        []string{"tenant_user"},
		Capabilities: []string{"member.write"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(sub, "secret1")
	cks := loginEntry(t, r, "staff@example.com", "secret1", "portal")
	w := doJSON(r, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"new@example.com","password":"secret1"}`, cks)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "MAIN_ACCOUNT_REQUIRED") {
		t.Fatalf("sub account create status=%d body=%s", w.Code, w.Body.String())
	}

	platform := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "admin"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"member.write"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	console := testCP(platform, "secret1")
	admin := loginEntry(t, console, "admin", "secret1", "console")
	denied := doJSON(console, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"new@example.com","password":"secret1"}`, admin)
	if denied.Code != http.StatusForbidden || !strings.Contains(denied.Body.String(), "tenant session required") {
		t.Fatalf("platform create status=%d body=%s", denied.Code, denied.Body.String())
	}
}

func TestCreateSubAccountValidatesPasswordBeforeStore(t *testing.T) {
	tid := int64(9)
	main := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "root@example.com"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"member.write"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid, TenantKind: "enterprise"},
	}
	r := testCP(main, "secret1")
	cks := loginEntry(t, r, "root@example.com", "secret1", "portal")
	w := doJSON(r, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"new@example.com","password":"12345"}`, cks)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "at least 6") {
		t.Fatalf("short password status=%d body=%s", w.Code, w.Body.String())
	}
	bad := doJSON(r, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"not-an-email","password":"secret1"}`, cks)
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "invalid email") {
		t.Fatalf("email status=%d body=%s", bad.Code, bad.Body.String())
	}
	longPass := strings.Repeat("密", 30)
	long := doJSON(r, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"new@example.com","password":"`+longPass+`"}`, cks)
	if long.Code != http.StatusBadRequest || !strings.Contains(long.Body.String(), "72 bytes") {
		t.Fatalf("long password status=%d body=%s", long.Code, long.Body.String())
	}
	han := strings.Repeat("测", 129)
	name := doJSON(r, http.MethodPost, "/api/v1/members/sub-accounts", `{"email":"new@example.com","password":"secret1","display_name":"`+han+`"}`, cks)
	if name.Code != http.StatusBadRequest || !strings.Contains(name.Body.String(), "display_name") {
		t.Fatalf("display name status=%d body=%s", name.Code, name.Body.String())
	}
}
