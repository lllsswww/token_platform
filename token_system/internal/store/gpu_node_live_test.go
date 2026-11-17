//go:build live

package store

import (
	"testing"

	"token_system/internal/testdb"
)

// run with: go test -tags live ./internal/store -run TestGPUNodeLive
func TestGPUNodeLiveMigrationIsIdempotent(t *testing.T) {
	st, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	// A database created before 1G: neither column exists, and there are rows.
	if _, err := st.DB.Exec("ALTER TABLE compute_instance DROP COLUMN node_name"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec("ALTER TABLE provisioning_job DROP COLUMN cluster_ref"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status)
		VALUES ('p-old', 'o-old', 1, '{}', 'ACTIVE')`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d on a pre-1G schema: %v", i+1, err)
		}
	}
	for _, c := range [][2]string{{"compute_instance", "node_name"}, {"provisioning_job", "cluster_ref"}} {
		if ok, err := st.hasColumn(c[0], c[1]); err != nil || !ok {
			t.Fatalf("%s.%s missing (err=%v)", c[0], c[1], err)
		}
	}
	var ref string
	if err := st.DB.QueryRow(`SELECT cluster_ref FROM provisioning_job WHERE provisioning_id = 'p-old'`).Scan(&ref); err != nil || ref != "" {
		t.Fatalf("an old job must come out with an empty cluster_ref: %q %v", ref, err)
	}
}
