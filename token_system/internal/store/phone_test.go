package store

import "testing"

func TestPhoneAccountBinding(t *testing.T) {
	kind, role, err := PhoneAccountBinding("personal")
	if err != nil || kind != "personal" || role != "individual" {
		t.Fatalf("personal kind=%s role=%s err=%v", kind, role, err)
	}
	if _, _, err := PhoneAccountBinding("enterprise"); err == nil {
		t.Fatal("phone registration must not grant enterprise admin")
	}
	if _, _, err := PhoneAccountBinding("join"); err == nil {
		t.Fatal("join is not a phone registration kind")
	}
}
