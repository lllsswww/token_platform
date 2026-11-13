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

// Needs a MySQL server (see audit_live_test.go):
//
//	go test -tags live ./internal/store -run TestKYCBacklogLive
//
// KYCBacklog counts submitted and reviewing applications, splits off those
// created before the cut-off and reports the oldest. Foreign keys are switched
// off on one connection so the test does not need tenant and user rows.
func TestKYCBacklogLive(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := st.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `SET FOREIGN_KEY_CHECKS = 0`); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		_, _ = conn.ExecContext(ctx, `DELETE FROM kyc_record WHERE id_number_hash LIKE 'live2c%'`)
	}
	clean()
	defer clean()

	// The whole table is counted, so measure the baseline first and compare deltas.
	cut := time.Now().Truncate(time.Second).Add(-24 * time.Hour)
	before, err := st.KYCBacklog(cut)
	if err != nil {
		t.Fatal(err)
	}

	seed := []struct {
		status  string
		created time.Time
	}{
		{"submitted", cut.Add(-30 * time.Hour)}, // overdue, and the oldest
		{"reviewing", cut.Add(-time.Second)},    // overdue by one second
		{"submitted", cut},                      // exactly at the cut-off: not older
		{"submitted", cut.Add(time.Hour)},       // waiting, not overdue
		{"verified", cut.Add(-48 * time.Hour)},  // done
		{"rejected", cut.Add(-48 * time.Hour)},  // done
	}
	for i, r := range seed {
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO kyc_record (tenant_id, user_id, id_type, id_number_hash, id_number_mask, status, created_at)
			VALUES (9300, 9300, 'id_card', ?, '****', ?, ?)`,
			fmt.Sprintf("live2c%s%02d", strings.Repeat("0", 50), i), r.status, r.created); err != nil {
			t.Fatal(err)
		}
	}

	got, err := st.KYCBacklog(cut)
	if err != nil {
		t.Fatal(err)
	}
	if got.Open-before.Open != 4 || got.Overdue-before.Overdue != 2 {
		t.Fatalf("open/overdue grew by %d/%d, want 4/2 (%+v -> %+v)", got.Open-before.Open, got.Overdue-before.Overdue, before, got)
	}
	if got.Oldest.IsZero() || got.Oldest.After(cut.Add(-30*time.Hour)) {
		t.Fatalf("oldest = %v, want at or before %v", got.Oldest, cut.Add(-30*time.Hour))
	}

	// one second later the boundary row becomes overdue
	later, err := st.KYCBacklog(cut.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if later.Overdue != got.Overdue+1 {
		t.Fatalf("moving the cut-off one second must add the boundary row: %d -> %d", got.Overdue, later.Overdue)
	}

	// a table with nobody waiting reads as zero, not as an error (checked on the
	// baseline, which is empty in a fresh throwaway database)
	if before.Open == 0 && (before.Overdue != 0 || !before.Oldest.IsZero()) {
		t.Fatalf("empty backlog = %+v", before)
	}
}
