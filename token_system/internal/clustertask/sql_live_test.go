//go:build live

package clustertask

import (
	"testing"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

func TestSQLBookMatchesTheMemoryRules(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	runBookScenarios(t, NewSQL(st.DB))
	runLateSuccess(t, NewSQL(st.DB))
	runRenewRelease(t, NewSQL(st.DB))

	for _, tbl := range []string{"cluster_task", "cluster_agent", "purchase_anchor"} {
		if _, err := st.DB.Exec("DROP TABLE " + tbl); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM cluster_agent`).Scan(&n); err != nil {
		t.Fatal(err)
	}
}
