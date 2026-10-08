package controlplane

import (
	"net/http"
	"strings"
	"testing"

	"token_system/internal/auth"
)

func TestPlatformCannotCreateConsumption(t *testing.T) {
	ident := auth.Identity{
		User:  auth.UserInfo{ID: 1, Name: "admin"},
		Roles: []string{"platform_admin"},
		Capabilities: []string{
			"recharge.write", "order.write", "token.issue", "order.read",
			"payment.settle", "payment.refund", "bill.write", "quota.write",
		},
		DataScope: auth.DataScope{Type: "platform"},
	}
	r := testCP(ident, "secret1")
	cks := loginCookie(t, r, "admin", "secret1")
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/recharges", `{"tenant_id":9,"amount":"10","psp":"wechat"}`},
		{http.MethodPost, "/api/v1/orders", `{"tenant_id":9}`},
		{http.MethodPost, "/api/v1/orders/1/pay", `{}`},
		{http.MethodPost, "/api/v1/orders/1/close", `{}`},
		{http.MethodPost, "/api/v1/tokens", `{"name":"k","tenant_id":9}`},
	} {
		w := doJSON(r, call.method, call.path, call.body, cks)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "tenant session required") {
			t.Fatalf("%s %s status=%d body=%s", call.method, call.path, w.Code, w.Body.String())
		}
	}
	complete := doJSON(r, http.MethodPost, "/api/v1/orders/1/complete", `{}`, cks)
	if complete.Code == http.StatusForbidden {
		t.Fatalf("complete must stay on order.write only, status=%d body=%s", complete.Code, complete.Body.String())
	}
}

func TestTenantConsumptionPassesAudience(t *testing.T) {
	tid := int64(9)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 4, Name: "tenant@example.com", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"recharge.write", "order.write", "token.issue"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(ident, "secret1")
	cks := loginEntry(t, r, ident.User.Name, "secret1", "portal")
	for _, path := range []string{"/api/v1/recharges", "/api/v1/orders"} {
		w := doJSON(r, http.MethodPost, path, `{"tenant_id":1,"amount":"10","psp":"wechat"}`, cks)
		if w.Code == http.StatusForbidden {
			t.Fatalf("%s rejected tenant session status=%d body=%s", path, w.Code, w.Body.String())
		}
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "billing") {
			t.Fatalf("%s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}
}

func TestTenantCannotRunConsoleWrites(t *testing.T) {
	tid := int64(9)
	ident := auth.Identity{
		User:  auth.UserInfo{ID: 4, Name: "tenant@example.com", EmailStatus: "verified"},
		Roles: []string{"tenant_admin"},
		Capabilities: []string{
			"payment.refund", "payment.settle", "bill.write", "quota.write",
			"channel.write", "provisioning.retry",
		},
		DataScope: auth.DataScope{Type: "tenant", TenantID: &tid},
	}
	r := testCP(ident, "secret1")
	cks := loginEntry(t, r, ident.User.Name, "secret1", "portal")
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/payments/1/refund", `{}`},
		{http.MethodPost, "/api/v1/payments/1/sandbox-pay", `{}`},
		{http.MethodPost, "/api/v1/bills", `{"tenant_id":9}`},
		{http.MethodPost, "/api/v1/quotas", `{"scope":"tenant","scope_id":9,"limit_value":10}`},
		{http.MethodPut, "/api/v1/quotas/1", `{"scope":"tenant","scope_id":9,"limit_value":10}`},
		{http.MethodDelete, "/api/v1/quotas/1", ``},
		{http.MethodPost, "/api/v1/channels", `{"name":"x","base_url":"http://127.0.0.1:1","credential":"k"}`},
		{http.MethodPost, "/api/v1/provisioning/1/retry", `{}`},
	} {
		w := doJSON(r, call.method, call.path, call.body, cks)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "platform session required") {
			t.Fatalf("%s %s status=%d body=%s", call.method, call.path, w.Code, w.Body.String())
		}
	}
	safety := doJSON(r, http.MethodPost, "/api/v1/safety/rules", `{"scope":"tenant","scope_id":9}`, cks)
	if safety.Code != http.StatusForbidden || !strings.Contains(safety.Body.String(), "safety.write") {
		t.Fatalf("safety status=%d body=%s", safety.Code, safety.Body.String())
	}
	if strings.Contains(safety.Body.String(), "platform session required") {
		t.Fatal("safety write must keep the existing tenant scope check")
	}
}
