//go:build live

package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"token_system/internal/testdb"
)

// Needs a MySQL server (MYSQL_DSN's database name is only a prefix, see
// internal/testdb):
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13331)/ix?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/store -run PagingIndexes -v
//
// Seeds 30000 rows in each of three tables, then compares the plan of the
// default-order page query without and with the paging indexes. The plans are
// logged; the test fails if the indexed plan still sorts the whole table.

func explainPlan(t *testing.T, s *Store, query string, args ...any) (key string, rows int64, extra string) {
	t.Helper()
	r, err := s.DB.Query("EXPLAIN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN: %v\n%s", err, query)
	}
	defer r.Close()
	cols, _ := r.Columns()
	var sb strings.Builder
	first := true
	for r.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := r.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		get := func(name string) string {
			for i, c := range cols {
				if c == name {
					if b, ok := vals[i].([]byte); ok {
						return string(b)
					}
					if vals[i] == nil {
						return ""
					}
					return fmt.Sprint(vals[i])
				}
			}
			return ""
		}
		if first { // the driving table is the first row of the plan
			key = get("key")
			fmt.Sscan(get("rows"), &rows)
			first = false
		}
		sb.WriteString(get("table") + ":" + get("type") + ":" + get("key") + ":" + get("Extra") + " | ")
	}
	return key, rows, sb.String()
}

func TestPagingIndexes(t *testing.T) {
	s, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	// a second Migrate on the same database must not fail (idempotent)
	if err := s.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	for _, ix := range pagingIndexes {
		if has, err := s.hasIndex(ix.table, ix.name); err != nil || !has {
			t.Fatalf("%s.%s missing after Migrate (%v)", ix.table, ix.name, err)
		}
	}

	const n = 30000
	conn, err := s.DB.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(context.Background(), q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	exec("SET FOREIGN_KEY_CHECKS = 0")
	exec("SET SESSION cte_max_recursion_depth = 100000")
	numbers := fmt.Sprintf("WITH RECURSIVE seq (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < %d) ", n)
	exec(`INSERT INTO compute_pool (name, cluster_ref, gpu_type, capacity) VALUES ('ix-pool', 'c', 'g', 10)`)
	exec(`INSERT INTO tenant (name, created_at) ` + numbers + `SELECT CONCAT('ix-tenant-', LPAD(n, 6, '0')), NOW(3) - INTERVAL n SECOND FROM seq`)
	exec(`INSERT INTO compute_instance (instance_id, pool_id, model, status, gpu_count, created_at)` + numbers + `SELECT CONCAT('ix-', LPAD(n, 6, '0')), (SELECT MIN(id) FROM compute_pool), CONCAT('m-', n % 50), 'running', 1, NOW(3) - INTERVAL n SECOND FROM seq`)
	exec(`INSERT INTO recon_ticket (ticket_no, bill_no, tenant_id, status, created_at)` + numbers + `SELECT CONCAT('RT-', LPAD(n, 6, '0')), CONCAT('B-', n), (SELECT MIN(id) FROM tenant), 'open', NOW(3) - INTERVAL n SECOND FROM seq`)
	exec("ANALYZE TABLE tenant, compute_instance, recon_ticket")

	type probe struct {
		name, query string
		index       string // the index the plan must use once the paging indexes exist; "" = informational only
	}
	probes := []probe{
		{"instances default order, page 1",
			`SELECT i.instance_id FROM compute_instance i JOIN compute_pool p ON p.id = i.pool_id
			 ORDER BY i.created_at DESC, i.instance_id DESC LIMIT 20 OFFSET 0`, "idx_compute_instance_created"},
		{"instances default order, offset 10000",
			`SELECT i.instance_id FROM compute_instance i JOIN compute_pool p ON p.id = i.pool_id
			 ORDER BY i.created_at DESC, i.instance_id DESC LIMIT 20 OFFSET 10000`, ""},
		{"recon tickets default order, page 1",
			`SELECT t.ticket_no FROM recon_ticket t LEFT JOIN tenant tn ON tn.id = t.tenant_id
			 ORDER BY t.created_at DESC LIMIT 20 OFFSET 0`, "idx_recon_ticket_created"},
		{"tenants sorted by name, page 1",
			`SELECT id FROM tenant ORDER BY name ASC, id ASC LIMIT 20 OFFSET 0`, "idx_tenant_name"},
	}
	timeIt := func(q string) time.Duration {
		best := time.Hour
		for i := 0; i < 5; i++ {
			start := time.Now()
			r, err := s.DB.Query(q)
			if err != nil {
				t.Fatal(err)
			}
			for r.Next() {
			}
			r.Close()
			if d := time.Since(start); d < best {
				best = d
			}
		}
		return best
	}

	before := map[string]time.Duration{}
	for _, ix := range pagingIndexes {
		if _, err := s.DB.Exec(fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", ix.table, ix.name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range probes {
		key, rows, extra := explainPlan(t, s, p.query)
		before[p.name] = timeIt(p.query)
		t.Logf("BEFORE %-38s key=%-12s rows=%-6d %v  %s", p.name, key, rows, before[p.name], extra)
	}

	// the migration adds them back on a database that lacks them
	if err := s.Migrate(); err != nil {
		t.Fatalf("Migrate on a database without the indexes: %v", err)
	}
	exec("ANALYZE TABLE tenant, compute_instance, recon_ticket")
	for _, p := range probes {
		key, rows, extra := explainPlan(t, s, p.query)
		d := timeIt(p.query)
		t.Logf("AFTER  %-38s key=%-12s rows=%-6d %v  %s", p.name, key, rows, d, extra)
		if p.index == "" {
			continue // an offset this deep (a third of the table) is the optimizer's call
		}
		if key != p.index {
			t.Errorf("%s: plan uses key %q, want %s (%s)", p.name, key, p.index, extra)
		}
		if strings.Contains(extra, "filesort") {
			t.Errorf("%s: still sorts the whole table: %s", p.name, extra)
		}
	}
}
