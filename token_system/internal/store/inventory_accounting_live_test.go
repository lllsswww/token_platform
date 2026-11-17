//go:build live

package store

import (
	"testing"

	"token_system/internal/testdb"
)

// run with: go test -tags live ./internal/store -run TestInventoryAccountingLive
func TestInventoryAccountingLiveMigrationIsIdempotent(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	// A database created before 1C: no accounting columns.
	for _, tbl := range []string{"cluster_storage", "cluster_network"} {
		if _, err := st.DB.Exec("ALTER TABLE " + tbl + " DROP COLUMN accounting, DROP COLUMN overcommit_ratio"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.DB.Exec(`INSERT INTO cluster_network (cluster_ref, network_id, fabric, bandwidth_mbps, observed_at)
		VALUES ('c1','n1','ib',1000,NOW())`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d on legacy tables: %v", i+1, err)
		}
	}
	for _, tbl := range []string{"cluster_storage", "cluster_network"} {
		for _, col := range []string{"accounting", "overcommit_ratio"} {
			if ok, err := st.hasColumn(tbl, col); err != nil || !ok {
				t.Fatalf("%s.%s missing (err=%v)", tbl, col, err)
			}
		}
	}
	var mode string
	var ratio float64
	if err := st.DB.QueryRow(`SELECT accounting, overcommit_ratio FROM cluster_network WHERE network_id='n1'`).Scan(&mode, &ratio); err != nil {
		t.Fatal(err)
	}
	if mode != "observed" || ratio != 1 {
		t.Fatalf("legacy row defaults: %q %v", mode, ratio)
	}
}
