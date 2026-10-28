package store

import "testing"

func TestUserSurfaceMixed(t *testing.T) {
	active := TenantBinding{TenantID: 9, RoleCode: "tenant_admin", Status: "active"}
	if !userSurfaceMixed([]string{"platform_admin"}, []TenantBinding{active}) {
		t.Fatal("platform role plus binding must be mixed")
	}
	if !userSurfaceMixed([]string{"ops_readonly"}, []TenantBinding{active}) {
		t.Fatal("ops role plus binding must be mixed")
	}
	if !userSurfaceMixed([]string{"billing_ops"}, []TenantBinding{active}) {
		t.Fatal("custom platform role plus binding must be mixed")
	}
	if userSurfaceMixed([]string{"tenant_admin"}, []TenantBinding{active}) {
		t.Fatal("tenant admin registration shape is one side")
	}
	if userSurfaceMixed([]string{"platform_admin"}, nil) {
		t.Fatal("platform role without a binding is one side")
	}
	if userSurfaceMixed([]string{"tenant_user"}, []TenantBinding{{TenantID: 9, RoleCode: "tenant_user", Status: "active"}}) {
		t.Fatal("tenant user binding is one side")
	}
	if userSurfaceMixed([]string{"individual"}, []TenantBinding{{TenantID: 3, RoleCode: "individual", Status: "active"}}) {
		t.Fatal("individual plus personal binding is one side")
	}
	if !userSurfaceMixed([]string{"operator"}, []TenantBinding{{TenantID: 9, RoleCode: "tenant_admin", Status: "active"}}) {
		t.Fatal("operator plus tenant binding is mixed")
	}
	if !userSurfaceMixed([]string{"ops"}, []TenantBinding{{TenantID: 9, RoleCode: "tenant_user", Status: "active"}}) {
		t.Fatal("ops plus tenant binding is mixed")
	}
	if !userSurfaceMixed([]string{"individual"}, []TenantBinding{{TenantID: 9, RoleCode: "tenant_user", Status: "active"}}) {
		t.Fatal("two customer identities are mixed")
	}
	two := []TenantBinding{
		{TenantID: 9, RoleCode: "tenant_user", Status: "active"},
		{TenantID: 10, RoleCode: "tenant_user", Status: "active", IsDefault: true},
	}
	if !userSurfaceMixed([]string{"tenant_user"}, two) {
		t.Fatal("two active bindings are mixed")
	}
	disabled := TenantBinding{TenantID: 9, RoleCode: "tenant_admin", Status: "disabled"}
	if userSurfaceMixed([]string{"platform_admin"}, []TenantBinding{disabled}) {
		t.Fatal("disabled binding does not count")
	}
	if !userSurfaceMixed([]string{"tenant_admin"}, []TenantBinding{{TenantID: 9, RoleCode: "platform_admin", Status: "active"}}) {
		t.Fatal("binding a platform role is mixed")
	}
}

func TestSurfaceRevokePairs(t *testing.T) {
	seen := map[[2]string]bool{}
	for _, pair := range surfaceRevokes() {
		seen[pair] = true
	}
	for _, code := range []string{
		"recharge.write", "order.write", "token.issue", "billing.test_topup",
		"playground.execute", "kb.read", "kb.write", "agent.read", "agent.write",
		"budget.read", "budget.write", "invoice.write", "provisioning.release",
	} {
		if !seen[[2]string{"platform_admin", code}] {
			t.Fatalf("platform_admin should drop %s", code)
		}
	}
	if seen[[2]string{"platform_admin", "token.write"}] {
		t.Fatal("platform keeps token.write")
	}
	for _, role := range []string{"operator", "ops", "ops_readonly"} {
		for _, code := range []string{"playground.execute", "kb.read", "agent.read", "budget.read"} {
			if !seen[[2]string{role, code}] {
				t.Fatalf("%s should drop %s", role, code)
			}
		}
	}
	if !seen[[2]string{"operator", "budget.write"}] {
		t.Fatal("operator should drop budget.write")
	}
	for _, code := range []string{"payment.refund", "tenant.write", "price.read", "quota.write", "safety.write", "hold.read", "provisioning.retry"} {
		if !seen[[2]string{"tenant_admin", code}] || !seen[[2]string{"tenant_user", code}] || !seen[[2]string{"individual", code}] {
			t.Fatalf("portal presets should drop %s", code)
		}
	}
	for _, code := range []string{"tenant.read", "ratelimit.read", "validate.read", "safety.read"} {
		if !seen[[2]string{"tenant_admin", code}] {
			t.Fatalf("tenant admin should drop %s", code)
		}
	}
	for _, code := range []string{"recharge.write", "order.write", "provisioning.read", "tool.read", "kb.write"} {
		if !seen[[2]string{"tenant_user", code}] {
			t.Fatalf("tenant user should drop %s", code)
		}
	}
	admin := map[string]bool{}
	for _, code := range platformAdminCodes() {
		admin[code] = true
	}
	if admin["order.write"] || admin["recharge.write"] || admin["token.issue"] || admin["billing.test_topup"] ||
		admin["playground.execute"] || admin["kb.read"] || admin["kb.write"] || admin["agent.read"] || admin["agent.write"] ||
		admin["budget.read"] || admin["budget.write"] || admin["invoice.write"] || admin["provisioning.release"] {
		t.Fatal("new platform admin seed still has a customer code")
	}
	if !admin["token.write"] || !admin["order.read"] || !admin["recharge.read"] || !admin["invoice.issue"] || !admin["tool.read"] {
		t.Fatal("platform admin seed dropped a code it must keep")
	}
	tenant := map[string]bool{}
	for _, code := range tenantAdminCodes() {
		tenant[code] = true
	}
	if tenant["quota.write"] || tenant["safety.write"] || tenant["payment.refund"] || tenant["price.read"] || tenant["tenant.read"] {
		t.Fatal("tenant admin seed still has a console code")
	}
	if !tenant["token.issue"] || !tenant["order.write"] || !tenant["recharge.write"] || !tenant["bill.read"] || !tenant["invoice.read"] || !tenant["invoice.write"] || !tenant["tool.read"] || !tenant["member.write"] {
		t.Fatal("tenant admin seed dropped a client code")
	}
	user := map[string]bool{}
	for _, code := range tenantUserCodes() {
		user[code] = true
	}
	if user["order.write"] || user["recharge.write"] || user["provisioning.read"] || user["tool.read"] || user["account.read"] {
		t.Fatal("tenant user seed still has a removed code")
	}
	if !user["token.read"] || !user["token.issue"] || !user["token.revoke"] || !user["token.write"] || !user["sku.read"] || !user["kb.read"] {
		t.Fatal("tenant user seed dropped a kept code")
	}
	opsSet := map[string]bool{}
	for _, code := range opsCodes() {
		opsSet[code] = true
		if !admin[code] {
			t.Fatalf("platform admin missing ops code %s", code)
		}
	}
	if opsSet["price.publish"] || opsSet["channel.write"] || opsSet["provisioning.release"] || opsSet["sku.read"] ||
		opsSet["playground.execute"] || opsSet["kb.read"] || opsSet["agent.read"] || opsSet["budget.read"] {
		t.Fatal("ops seed has a code it must not have")
	}
	for _, code := range readOnlyCodes() {
		if code == "playground.execute" || code == "kb.read" || code == "agent.read" || code == "budget.read" {
			t.Fatalf("readonly seed still has %s", code)
		}
	}
	for _, code := range operatorCodes() {
		if !admin[code] {
			t.Fatalf("platform admin missing operator code %s", code)
		}
	}
	op := map[string]bool{}
	for _, code := range operatorCodes() {
		op[code] = true
	}
	if op["payment.refund"] || op["bill.write"] || op["iam.write"] || op["channel.write"] || op["order.write"] || op["recharge.write"] ||
		op["budget.write"] || op["playground.execute"] || op["kb.read"] || op["agent.read"] || op["budget.read"] {
		t.Fatal("operator seed has a forbidden write")
	}
	if !op["sku.write"] || !op["price.publish"] || !op["credit.grant"] || !op["quota.write"] || !op["invoice.read"] || !op["invoice.issue"] || op["invoice.write"] {
		t.Fatal("operator seed dropped a commerce write or gained invoice.write")
	}
	person := map[string]bool{}
	for _, code := range individualCodes() {
		person[code] = true
	}
	if person["member.read"] || person["member.write"] || !person["tool.read"] || !person["kyc.write"] || !person["token.issue"] {
		t.Fatal("individual pack is not the consumption set")
	}
	if !tenant["notify.read"] || !tenant["notify.write"] || !person["notify.read"] || !person["notify.write"] {
		t.Fatal("tenant admin and individual subscribe with capability codes")
	}
	if tenant["notify.admin.read"] || person["notify.admin.read"] || user["notify.admin.read"] {
		t.Fatal("portal roles must not seed the console delivery cap")
	}
	if !user["notify.read"] || user["notify.write"] {
		t.Fatal("tenant user reads inbox and does not manage subscriptions")
	}
	if !admin["notify.read"] || !admin["notify.write"] || !admin["notify.admin.read"] {
		t.Fatal("platform admin seed missing notify caps")
	}
	if !opsSet["notify.admin.read"] || opsSet["notify.write"] {
		t.Fatal("ops reads delivery logs and does not manage customer subscriptions")
	}
	if !op["notify.admin.read"] || op["notify.write"] {
		t.Fatal("operator reads delivery logs and does not manage customer subscriptions")
	}
}
