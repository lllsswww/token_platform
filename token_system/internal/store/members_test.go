package store

import (
	"strings"
	"testing"
)

func TestNormalizeDisplayNameCountsCharacters(t *testing.T) {
	name := strings.Repeat("测", 128)
	got, err := NormalizeDisplayName("  " + name + "  ")
	if err != nil || got != name {
		t.Fatalf("128 han chars should fit, err=%v len=%d", err, len(got))
	}
	if _, err := NormalizeDisplayName(strings.Repeat("测", 129)); err == nil {
		t.Fatal("129 han chars must be rejected")
	}
}

func TestAccountKind(t *testing.T) {
	if AccountKind("tenant_admin") != "main" || AccountKind("individual") != "main" {
		t.Fatal("tenant and personal roots are the main account")
	}
	if AccountKind("tenant_user") != "sub" {
		t.Fatal("tenant_user is a sub account of the tenant")
	}
	if AccountKind("platform_admin") != "" {
		t.Fatal("platform roles are outside the main/sub account model")
	}
}
