package store

import (
	"strings"
	"testing"
)

func TestUsageWhereSuccessOnly(t *testing.T) {
	where, args := usageWhere(UsageQuery{TenantID: 9, SuccessOnly: true})
	if where == "" {
		t.Fatal("expected WHERE clause")
	}
	for _, part := range []string{
		"e.tenant_id = ?",
		"e.status_code >= 200",
		"e.status_code < 400",
		"e.usage_incomplete = 0",
	} {
		if !strings.Contains(where, part) {
			t.Fatalf("missing %q in where=%q", part, where)
		}
	}
	if len(args) != 1 || args[0] != int64(9) {
		t.Fatalf("args=%v", args)
	}
}

func TestResourceSampleWhereKeepsThisTenantAndUnattributed(t *testing.T) {
	where, args := resourceSampleWhere(" ri-1 ", 9)
	if where != " WHERE e.resource_id = ? AND (e.tenant_id = ? OR e.tenant_id = 0)" {
		t.Fatalf("where=%q", where)
	}
	if len(args) != 2 || args[0] != "ri-1" || args[1] != int64(9) {
		t.Fatalf("args=%v", args)
	}
}
