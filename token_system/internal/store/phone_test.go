package store

import "testing"

func TestPhoneAccountBinding(t *testing.T) {
	kind, role, err := PhoneAccountBinding("personal")
	if err != nil || kind != "personal" || role != "individual" {
		t.Fatalf("personal kind=%s role=%s err=%v", kind, role, err)
	}
	kind, role, err = PhoneAccountBinding("enterprise")
	if err != nil || kind != "enterprise" || role != "tenant_admin" {
		t.Fatalf("enterprise kind=%s role=%s err=%v", kind, role, err)
	}
	if _, _, err := PhoneAccountBinding("join"); err == nil {
		t.Fatal("join is not a phone registration kind")
	}
}
