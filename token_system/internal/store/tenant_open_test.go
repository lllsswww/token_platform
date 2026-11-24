package store

import "testing"

func TestPortalMainRole(t *testing.T) {
	role, err := PortalMainRole(TenantPersonal)
	if err != nil || role != "individual" {
		t.Fatalf("personal: %s %v", role, err)
	}
	role, err = PortalMainRole(TenantEnterprise)
	if err != nil || role != "tenant_admin" {
		t.Fatalf("enterprise: %s %v", role, err)
	}
	if _, err := PortalMainRole("other"); err != ErrTenantKind {
		t.Fatalf("kind: %v", err)
	}
}

func TestApplyTenantFactOpened(t *testing.T) {
	dst := map[int64]TenantCustomer{}
	applyTenantFact(dst, 4, 1, 0, &TenantOwner{UserID: 9, RoleCode: "individual", Phone: "13800138000"})
	got := dst[4]
	if !got.LoginReady || got.Opened || got.AccountReady || got.Owner.Phone != "13800138000" {
		t.Fatalf("wallet missing: %+v", got)
	}
	applyTenantFact(dst, 4, 1, 1, &TenantOwner{UserID: 9, RoleCode: "individual", Phone: "13800138000"})
	got = dst[4]
	if !got.Opened || got.MemberCount != 1 {
		t.Fatalf("opened: %+v", got)
	}
}

func TestApplyTenantFactPrefersAdmin(t *testing.T) {
	dst := map[int64]TenantCustomer{}
	applyTenantFact(dst, 2, 2, 1, &TenantOwner{UserID: 1, RoleCode: "individual"})
	applyTenantFact(dst, 2, 2, 1, &TenantOwner{UserID: 8, RoleCode: "tenant_admin", DisplayName: "主账号"})
	if dst[2].Owner == nil || dst[2].Owner.UserID != 8 || !dst[2].Opened {
		t.Fatalf("admin should win: %+v", dst[2])
	}
	applyTenantFact(dst, 2, 2, 1, &TenantOwner{UserID: 1, RoleCode: "individual"})
	if dst[2].Owner.UserID != 8 {
		t.Fatalf("individual must not replace admin: %+v", dst[2].Owner)
	}
}

func TestApplyTenantFactWithoutOwner(t *testing.T) {
	dst := map[int64]TenantCustomer{}
	applyTenantFact(dst, 6, 0, 1, nil)
	got := dst[6]
	if got.LoginReady || got.Opened || !got.AccountReady || got.Owner != nil {
		t.Fatalf("shell: %+v", got)
	}
}
