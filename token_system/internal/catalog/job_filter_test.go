package catalog

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJobWhere(t *testing.T) {
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		f      ListFilter
		clause string
		args   []any
	}{
		{"empty", ListFilter{}, "1=1", []any{}},
		{"tenant", ListFilter{TenantID: 9}, "1=1 AND tenant_id = ?", []any{int64(9)}},
		{"one status", ListFilter{Status: " FAILED "}, "1=1 AND status = ?", []any{"FAILED"}},
		{"several statuses", ListFilter{Status: "FAILED, PARTIAL,,ROLLED_BACK"}, "1=1 AND status IN (?,?,?)", []any{"FAILED", "PARTIAL", "ROLLED_BACK"}},
		{"only commas", ListFilter{Status: " , ,"}, "1=1", []any{}},
		{"window is [from, to)", ListFilter{From: from, To: to}, "1=1 AND created_at >= ? AND created_at < ?", []any{from, to}},
		{
			"search matches both ids",
			ListFilter{Query: " ord-1 "},
			"1=1 AND (order_id LIKE ? ESCAPE '!' OR provisioning_id LIKE ? ESCAPE '!')",
			[]any{"%ord-1%", "%ord-1%"},
		},
		{
			"everything",
			ListFilter{TenantID: 3, Status: "ACTIVE", From: from, To: to, Query: "x"},
			"1=1 AND tenant_id = ? AND status = ? AND created_at >= ? AND created_at < ? AND (order_id LIKE ? ESCAPE '!' OR provisioning_id LIKE ? ESCAPE '!')",
			[]any{int64(3), "ACTIVE", from, to, "%x%", "%x%"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clause, args := jobWhere(tc.f)
			if clause != tc.clause {
				t.Fatalf("clause\n got %q\nwant %q", clause, tc.clause)
			}
			if !reflect.DeepEqual(args, tc.args) {
				t.Fatalf("args got %#v want %#v", args, tc.args)
			}
		})
	}
}

// Whatever the caller sends only ever reaches the database as a bound
// argument, never as SQL text.
func TestJobWhereKeepsUserInputOutOfSQLText(t *testing.T) {
	evil := "x'; DROP TABLE provisioning_job; --"
	clause, args := jobWhere(ListFilter{Status: evil, Query: evil})
	if strings.Contains(clause, "DROP") || strings.Contains(clause, "'x") {
		t.Fatalf("user input leaked into SQL: %s", clause)
	}
	if len(args) != 3 || args[0] != evil || args[1] != "%"+likeEscape(evil)+"%" {
		t.Fatalf("args: %#v", args)
	}
}

func TestJobWhereCapsStatusList(t *testing.T) {
	many := strings.Repeat("A,", 40)
	_, args := jobWhere(ListFilter{Status: many})
	if len(args) != maxStatusFilter {
		t.Fatalf("got %d status args, want cap %d", len(args), maxStatusFilter)
	}
}

func TestLikeEscape(t *testing.T) {
	for in, want := range map[string]string{
		"plain": "plain",
		"50%":   "50!%",
		"a_b":   "a!_b",
		"wow!":  "wow!!",
		"%_!":   "!%!_!!",
		"中文-订单": "中文-订单",
	} {
		if got := likeEscape(in); got != want {
			t.Errorf("likeEscape(%q) = %q, want %q", in, got, want)
		}
	}
}
