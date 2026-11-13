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
//	go test -tags live ./internal/catalog -run LiveStuck -v
//
// Checks StuckJobs against plain SQL: only the asked statuses, strictly older
// than the cut-off, with the oldest timestamp per the whole set.
func TestLiveStuckJobs(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	clean := func() { _, _ = st.DB.Exec(`DELETE FROM provisioning_job WHERE order_id LIKE 'live2c-%'`) }
	clean()
	defer clean()

	cut := time.Now().Truncate(time.Second).Add(-15 * time.Minute)
	rows := []struct {
		status string
		at     time.Time
	}{
		{JobFailed, cut.Add(-40 * time.Minute)},    // stuck, the oldest
		{JobFailed, cut.Add(-time.Second)},         // stuck, one second past the limit
		{JobFailed, cut},                           // exactly at the cut-off: not older, not stuck
		{JobFailed, cut.Add(time.Minute)},          // recent
		{JobPartial, cut.Add(-5 * time.Minute)},    // stuck
		{JobRolledBack, cut.Add(-time.Hour)},       // finished compensation, not asked
		{JobActive, cut.Add(-time.Hour)},           // healthy
		{JobProvisioning, cut.Add(-3 * time.Hour)}, // in flight, not asked
	}
	for i, r := range rows {
		if _, err := st.DB.Exec(`
			INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, updated_at)
			VALUES (?, ?, 9200, '{}', ?, ?)`,
			fmt.Sprintf("prov-live2c-%02d", i), fmt.Sprintf("live2c-%02d", i), r.status, r.at); err != nil {
			t.Fatal(err)
		}
	}

	s := NewStore(st.DB)
	ctx := context.Background()
	// Other rows of the shared test table may be stuck too, so compare with SQL
	// run over the same predicate instead of fixed numbers.
	got, err := s.StuckJobs(ctx, []string{JobFailed, JobPartial}, cut)
	if err != nil {
		t.Fatal(err)
	}
	var wantFailed, wantPartial int
	var wantOldest time.Time
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job WHERE status = 'FAILED' AND updated_at < ?`, cut).Scan(&wantFailed); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM provisioning_job WHERE status = 'PARTIAL' AND updated_at < ?`, cut).Scan(&wantPartial); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT MIN(updated_at) FROM provisioning_job WHERE status IN ('FAILED','PARTIAL') AND updated_at < ?`, cut).Scan(&wantOldest); err != nil {
		t.Fatal(err)
	}
	if got.ByStatus[JobFailed] != wantFailed || got.ByStatus[JobPartial] != wantPartial || got.Count != wantFailed+wantPartial {
		t.Fatalf("StuckJobs = %+v, SQL says failed=%d partial=%d", got, wantFailed, wantPartial)
	}
	if !got.Oldest.Equal(wantOldest) {
		t.Fatalf("oldest = %v, SQL says %v", got.Oldest, wantOldest)
	}
	if got.ByStatus[JobFailed] < 2 || got.ByStatus[JobPartial] < 1 {
		t.Fatalf("the seeded stuck rows are missing: %+v", got)
	}

	// the exactly-at-cut-off row is excluded, one second earlier is included
	only, err := s.StuckJobs(ctx, []string{JobFailed}, cut)
	if err != nil {
		t.Fatal(err)
	}
	later, err := s.StuckJobs(ctx, []string{JobFailed}, cut.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if later.ByStatus[JobFailed] != only.ByStatus[JobFailed]+1 {
		t.Fatalf("moving the cut-off one second must add exactly the boundary row: %d -> %d", only.ByStatus[JobFailed], later.ByStatus[JobFailed])
	}

	// statuses that were not asked never leak in
	none, err := s.StuckJobs(ctx, []string{JobActive}, cut.Add(-24*365*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if none.ByStatus[JobFailed] != 0 || none.ByStatus[JobPartial] != 0 {
		t.Fatalf("asked for ACTIVE only: %+v", none)
	}
	empty, err := s.StuckJobs(ctx, nil, cut)
	if err != nil || empty.Count != 0 {
		t.Fatalf("no statuses = no query: %+v, %v", empty, err)
	}
}
