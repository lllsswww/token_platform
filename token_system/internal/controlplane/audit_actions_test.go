package controlplane

import "testing"

func TestAuditActionOptionsMatchTheTable(t *testing.T) {
	got := auditActionOptions()
	if len(got) == 0 {
		t.Fatal("empty")
	}
	seen := map[string]struct{}{}
	for _, action := range got {
		if _, dup := seen[action]; dup {
			t.Fatalf("duplicate %s", action)
		}
		seen[action] = struct{}{}
	}
	for _, missing := range []string{"alert.silence", "bill.adjust", "recharge.create", "quality_score.create"} {
		if _, ok := seen[missing]; !ok {
			t.Fatalf("missing %s", missing)
		}
	}
	for _, banned := range []string{"recharge.write", "bill.write"} {
		if _, ok := seen[banned]; ok {
			t.Fatalf("%s is a capability, not an audit action", banned)
		}
	}
}
