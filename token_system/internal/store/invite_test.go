package store

import (
	"errors"
	"testing"

	"token_system/internal/auth"
)

func TestBindingGateReleasesOnlyPersonal(t *testing.T) {
	personal, already, err := BindingGate([]auth.BindRow{
		{TenantID: 2, RoleCode: "individual", Status: "active", TenantKind: TenantPersonal},
		{TenantID: 2, RoleCode: "individual", Status: "disabled", TenantKind: TenantPersonal},
	}, 9)
	if err != nil || already || len(personal) != 1 || personal[0] != 2 {
		t.Fatalf("personal release: %+v already=%v err=%v", personal, already, err)
	}
	if _, _, err := BindingGate([]auth.BindRow{
		{TenantID: 4, RoleCode: "tenant_user", Status: "active", TenantKind: TenantEnterprise},
	}, 9); !errors.Is(err, ErrBindingHeld) {
		t.Fatal("another enterprise binding must block")
	}
	_, already, err = BindingGate([]auth.BindRow{
		{TenantID: 9, RoleCode: "tenant_user", Status: "active", TenantKind: TenantEnterprise},
	}, 9)
	if err != nil || !already {
		t.Fatal("same tenant is already a member")
	}
}
