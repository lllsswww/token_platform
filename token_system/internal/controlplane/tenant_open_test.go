package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"token_system/internal/auth"
)

func TestCreateTenantRequiresKindAndOwner(t *testing.T) {
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 7, Name: "ops"},
		Capabilities: []string{"tenant.write"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	r := testCP(ident, "secret1")
	cks := loginCookie(t, r, "ops", "secret1")

	cases := []struct {
		body string
		want string
	}{
		{`{"name":"Acme"}`, "KIND_REQUIRED"},
		{`{"name":"Acme","kind":"personal","display_name":"甲","password":"secret1"}`, "PHONE_REQUIRED"},
		{`{"name":"Acme","kind":"enterprise","display_name":"甲","password":"secret1"}`, "OWNER_CONTACT_REQUIRED"},
		{`{"name":"Acme","kind":"personal","display_name":"甲","phone":"13800138000","password":"12345"}`, "password must be at least 6 characters"},
		{`{"name":"Acme","kind":"personal","display_name":"甲","phone":"123","password":"secret1"}`, "invalid phone"},
	}
	for _, tc := range cases {
		w := doJSON(r, http.MethodPost, "/api/v1/tenants", tc.body, cks)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
			t.Fatalf("body %s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
}
