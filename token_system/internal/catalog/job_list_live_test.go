//go:build live

package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server. The database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13307)/catalog_live?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/catalog -run LiveJobList -v
//
// Seeds 68 provisioning jobs for three tenants and checks paging, the
// filters and the stats against plain SQL counts.
func TestLiveJobListPagingFiltersAndStats(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = st.DB.Exec(`DELETE FROM provisioning_job WHERE order_id LIKE 'live2a-%'`) }
	clean()
	defer clean()

	statuses := []string{JobActive, JobActive, JobActive, JobFailed, JobProvisioning, JobPending, JobRolledBack, JobPartial}
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	const n = 68
	for i := 0; i < n; i++ {
		tenant := int64(9100 + i%3)
		created := base.Add(time.Duration(i) * 24 * time.Hour) // one job per day
		order := fmt.Sprintf("live2a-%03d", i)
		if i == 5 { // an order number with LIKE wildcards in it
			order = "live2a-50%_x"
		}
		if _, err := st.DB.Exec(`
			INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, created_at)
			VALUES (?, ?, ?, '{}', ?, ?)`,
			fmt.Sprintf("prov-live2a-%03d", i), order, tenant, statuses[i%len(statuses)], created); err != nil {
			t.Fatal(err)
		}
	}

	s := NewStore(st.DB)
	ctx := context.Background()
	count := func(where string, args ...any) int {
		t.Helper()
		var c int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job WHERE order_id LIKE 'live2a-%' AND `+where, args...).Scan(&c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	// the test table may hold other rows, so every list is also narrowed by q
	f := func(g ListFilter) ListFilter { g.Query = "live2a-"; return g }

	// paging: 68 rows, 20 per page -> 4 pages, no row repeated or lost
	seen := map[string]bool{}
	for page := 1; page <= 4; page++ {
		items, total, err := s.ListJobs(ctx, f(ListFilter{Page: page, PageSize: 20}))
		if err != nil {
			t.Fatal(err)
		}
		if total != n {
			t.Fatalf("page %d: total %d, want %d", page, total, n)
		}
		want := 20
		if page == 4 {
			want = 8
		}
		if len(items) != want {
			t.Fatalf("page %d: %d rows, want %d", page, len(items), want)
		}
		for _, it := range items {
			if seen[it.ProvisioningID] {
				t.Fatalf("%s appears on two pages", it.ProvisioningID)
			}
			seen[it.ProvisioningID] = true
		}
	}
	if len(seen) != n {
		t.Fatalf("paged through %d rows, want %d", len(seen), n)
	}
	if items, total, _ := s.ListJobs(ctx, f(ListFilter{Page: 5, PageSize: 20})); len(items) != 0 || total != n {
		t.Fatalf("past the end: %d rows total %d", len(items), total)
	}

	// newest first
	items, _, _ := s.ListJobs(ctx, f(ListFilter{PageSize: 2}))
	if items[0].OrderID != "live2a-067" {
		t.Fatalf("first row %s, want the newest live2a-067", items[0].OrderID)
	}

	// status, single and multiple, equals SQL
	for _, sel := range []string{JobFailed, JobFailed + "," + JobPartial + "," + JobRolledBack} {
		_, total, err := s.ListJobs(ctx, f(ListFilter{Status: sel, PageSize: 5}))
		if err != nil {
			t.Fatal(err)
		}
		var want int
		switch sel {
		case JobFailed:
			want = count(`status = 'FAILED'`)
		default:
			want = count(`status IN ('FAILED','PARTIAL','ROLLED_BACK')`)
		}
		if total != want || want == 0 {
			t.Fatalf("status %q: total %d, SQL says %d", sel, total, want)
		}
	}

	// tenant
	_, total, _ := s.ListJobs(ctx, f(ListFilter{TenantID: 9100}))
	if want := count(`tenant_id = 9100`); total != want || want == 0 {
		t.Fatalf("tenant filter: %d vs SQL %d", total, want)
	}

	// time window [from, to): 2026-10-10 .. 2026-10-20 covers 10 daily jobs
	from := time.Date(2026, 10, 10, 0, 0, 0, 0, time.Local)
	to := time.Date(2026, 10, 20, 0, 0, 0, 0, time.Local)
	_, total, _ = s.ListJobs(ctx, f(ListFilter{From: from, To: to}))
	if want := count(`created_at >= ? AND created_at < ?`, from, to); total != 10 || want != 10 {
		t.Fatalf("time window: %d (SQL %d), want 10", total, want)
	}

	// search: by order number, by provisioning id, and wildcards are literal
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "live2a-042"}); total != 1 {
		t.Fatalf("search by order: %d", total)
	}
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "PROV-LIVE2A-007"}); total != 1 {
		t.Fatalf("search by provisioning id (case-insensitive): %d", total)
	}
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "50%_x"}); total != 1 {
		t.Fatalf("a literal %% and _ must match only the row that has them, got %d", total)
	}
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "%"}); total != 1 {
		t.Fatalf("a bare %% is a literal, it must match only the one row containing it, got %d", total)
	}
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "live2a-0_1"}); total != 0 {
		t.Fatalf("_ must not act as a single-character wildcard, got %d", total)
	}
	if _, total, _ = s.ListJobs(ctx, ListFilter{Query: "x'; DROP TABLE provisioning_job; --"}); total != 0 {
		t.Fatalf("injection string matched %d rows", total)
	}

	// stats: whole table, per tenant, unaffected by anything else; must equal GROUP BY
	all, err := s.JobStats(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sqlTotal int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job`).Scan(&sqlTotal); err != nil {
		t.Fatal(err)
	}
	if all.Total != sqlTotal {
		t.Fatalf("stats total %d, SQL %d", all.Total, sqlTotal)
	}
	for _, status := range []string{JobPending, JobProvisioning, JobActive, JobFailed, JobRolledBack, JobPartial} {
		var c int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job WHERE status = ?`, status).Scan(&c); err != nil {
			t.Fatal(err)
		}
		if got, ok := all.ByStatus[status]; !ok || got != c {
			t.Fatalf("stats %s = %d (present=%v), SQL %d", status, got, ok, c)
		}
	}
	one, err := s.JobStats(ctx, 9101)
	if err != nil {
		t.Fatal(err)
	}
	var tenantTotal int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job WHERE tenant_id = 9101`).Scan(&tenantTotal)
	if one.Total != tenantTotal || tenantTotal == 0 || tenantTotal >= sqlTotal {
		t.Fatalf("tenant stats %d, SQL %d, all %d", one.Total, tenantTotal, all.Total)
	}
	none, err := s.JobStats(ctx, 987654)
	if err != nil || none.Total != 0 || len(none.ByStatus) != 6 {
		t.Fatalf("empty tenant: %+v %v", none, err)
	}
}
