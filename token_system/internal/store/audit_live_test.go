//go:build live

package store

import (
	"testing"

	"token_system/internal/testdb"
)

// Needs a MySQL server: MYSQL_DSN=root:token@tcp(127.0.0.1:13306)/live?parseTime=true&multiStatements=true
// run with: go test -tags live ./internal/store -run TestAuditLive
//
// The test runs in a database of its own (internal/testdb), so it can be run
// again and next to other packages' live tests. It used to insert a legacy row
// into the shared database and expect exactly one, which failed the second time.
func TestAuditLiveMigrationIsIdempotent(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Fresh database, then a second start.
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d on a fresh database: %v", i+1, err)
		}
	}

	// A database created before this change: no new columns, no new index.
	if _, err := st.DB.Exec(`ALTER TABLE admin_audit
		DROP INDEX idx_audit_request,
		DROP COLUMN ip, DROP COLUMN request_id, DROP COLUMN tenant_id,
		DROP COLUMN reason, DROP COLUMN before_json, DROP COLUMN after_json`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO admin_audit (actor_user_id, action, target_type, target_id, result)
		VALUES (1, 'legacy.row', 'x', '1', 'ok')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d on a legacy admin_audit: %v", i+1, err)
		}
	}
	for _, col := range []string{"ip", "request_id", "tenant_id", "reason", "before_json", "after_json"} {
		ok, err := st.hasColumn("admin_audit", col)
		if err != nil || !ok {
			t.Fatalf("column %s missing after migrate (err=%v)", col, err)
		}
	}
	if ok, err := st.hasIndex("admin_audit", "idx_audit_request"); err != nil || !ok {
		t.Fatalf("idx_audit_request missing (err=%v)", err)
	}

	// The legacy row survives with empty defaults.
	rows, _, err := st.ListAudit(AuditQuery{Action: "legacy.row"})
	if err != nil || len(rows) != 1 || rows[0].IP != "" || rows[0].BeforeJSON != "" {
		t.Fatalf("legacy row: %+v err=%v", rows, err)
	}

	// New fields round-trip, including JSON and a non-ASCII reason.
	err = st.AppendAudit(AuditRow{
		ActorUserID: 1, Action: "price.publish", TargetType: "price_plan", TargetID: "5", Result: "ok",
		IP: "203.0.113.9", RequestID: "req-live-0001", TenantID: 7, Reason: "季度调价",
		BeforeJSON: `{"status":"draft"}`, AfterJSON: `{"status":"published"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Invalid JSON must not fail the insert; it is stored as NULL.
	if err := st.AppendAudit(AuditRow{ActorUserID: 1, Action: "bad.json", TargetType: "x", BeforeJSON: `{oops`}); err != nil {
		t.Fatalf("invalid json must be dropped, not fail: %v", err)
	}
	rows, _, err = st.ListAudit(AuditQuery{Action: "price.publish"})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	r := rows[0]
	if r.IP != "203.0.113.9" || r.RequestID != "req-live-0001" || r.TenantID != 7 || r.Reason != "季度调价" ||
		r.BeforeJSON != `{"status": "draft"}` || r.AfterJSON != `{"status": "published"}` {
		t.Fatalf("round trip: %+v", r)
	}
	rows, _, _ = st.ListAudit(AuditQuery{Action: "bad.json"})
	if len(rows) != 1 || rows[0].BeforeJSON != "" {
		t.Fatalf("bad json row: %+v", rows)
	}
}
