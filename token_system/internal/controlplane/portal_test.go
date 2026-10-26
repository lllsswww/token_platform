package controlplane

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
)

func TestNormalizeEmail(t *testing.T) {
	got, err := normalizeEmail("  Alice@Example.COM ")
	if err != nil || got != "alice@example.com" {
		t.Fatalf("got %q err %v", got, err)
	}
	if _, err := normalizeEmail("not-an-email"); err == nil {
		t.Fatal("expected invalid email")
	}
}

func TestRegisterBodyHashStable(t *testing.T) {
	a := store.RegisterBodyHash("星河", "a@example.com", "secret1")
	b := store.RegisterBodyHash("星河", "a@example.com", "secret1")
	c := store.RegisterBodyHash("星河", "a@example.com", "secret2")
	if a != b || a == c || len(a) != 64 {
		t.Fatalf("a=%s c=%s", a, c)
	}
}

func TestPublicAPIClosed(t *testing.T) {
	tid := int64(9)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", Email: "tenant@example.com", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"token.read", "recharge.read", "recharge.write", "order.read", "bill.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(ident, "secret1")
	for _, rt := range r.Routes() {
		if strings.Contains(rt.Path, "/customer") {
			t.Fatalf("customer API must not exist: %s", rt.Path)
		}
		if !strings.HasPrefix(rt.Path, "/api/") {
			continue
		}
		if publicRoute(rt.Method, rt.Path) {
			continue
		}
		path := concretePath(rt.Path)
		w := doJSON(r, rt.Method, path, `{}`, nil)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without login status=%d body=%s", rt.Method, path, w.Code, w.Body.String())
		}
	}
}

func TestPublicAllowlistCanDropRegister(t *testing.T) {
	srv := &Server{
		Auth:      &stubAuth{name: "admin", password: "secret1", ident: auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}},
		Sessions:  auth.NewMemoryStore(time.Hour),
		PublicAPI: []string{"POST /api/v1/auth/login"},
	}
	r := srv.Engine()
	w := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"tenant_name":"a","email":"a@b.co","password":"secret1"}`, nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("register status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestTenantWriteWithoutCapabilityForbidden(t *testing.T) {
	tid := int64(9)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", EmailStatus: "verified"},
		Roles:        []string{"tenant_user"},
		Capabilities: []string{"token.read", "recharge.read", "order.read", "bill.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(ident, "secret1")
	cks := loginEntry(t, r, "tenant@example.com", "secret1", "portal")
	w := doJSON(r, http.MethodPost, "/api/v1/channels", `{"name":"x","base_url":"http://127.0.0.1:1","credential":"k"}`, cks)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "channel.write") {
		t.Fatalf("channel write status=%d body=%s", w.Code, w.Body.String())
	}
	price := doJSON(r, http.MethodPost, "/api/v1/price-plans", `{"public_model":"m"}`, cks)
	if price.Code != http.StatusForbidden || !strings.Contains(price.Body.String(), "price.publish") {
		t.Fatalf("price status=%d body=%s", price.Code, price.Body.String())
	}
	bill := doJSON(r, http.MethodPost, "/api/v1/bills", `{"tenant_id":9}`, cks)
	if bill.Code != http.StatusForbidden || !strings.Contains(bill.Body.String(), "bill.write") {
		t.Fatalf("bill status=%d body=%s", bill.Code, bill.Body.String())
	}
}

func TestUnverifiedEmailBlocksRecharge(t *testing.T) {
	tid := int64(9)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", Email: "tenant@example.com", EmailStatus: "unverified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"recharge.write"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	base := &Server{
		Auth:                 &stubAuth{name: ident.User.Name, password: "secret1", ident: ident},
		Sessions:             auth.NewMemoryStore(time.Hour),
		RequireVerifiedEmail: true,
	}
	r := base.Engine()
	cks := loginEntry(t, r, ident.User.Name, "secret1", "portal")
	w := doJSON(r, http.MethodPost, "/api/v1/recharges", `{"tenant_id":1,"amount":"10","psp":"wechat"}`, cks)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "EMAIL_UNVERIFIED") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestRegisterValidationIsPublic(t *testing.T) {
	r := testCP(auth.Identity{User: auth.UserInfo{ID: 1, Name: "admin"}}, "secret1")
	w := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"path":"personal","email":"bad","password":"x"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	blocked := doJSON(r, http.MethodPost, "/api/v1/auth/register", `{"tenant_name":"星河","email":"a@example.com","password":"secret1"}`, nil)
	if blocked.Code != http.StatusForbidden || !strings.Contains(blocked.Body.String(), "ENTERPRISE_APPLY_REQUIRED") {
		t.Fatalf("status=%d body=%s", blocked.Code, blocked.Body.String())
	}
}

func publicRoute(method, path string) bool {
	key := method + " " + path
	for _, item := range DefaultPublicAPI() {
		if item == key {
			return true
		}
	}
	return false
}

func concretePath(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, ":") || strings.HasPrefix(p, "*") {
			parts[i] = "1"
		}
	}
	return strings.Join(parts, "/")
}
