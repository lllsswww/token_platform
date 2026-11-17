//go:build live

package catalog

import (
	"context"
	"reflect"
	"sort"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (see job_list_live_test.go for the DSN):
//
//	go test -tags live ./internal/catalog -run LiveInstanceRange -v
//
// The resource list takes the same creation-time window as the job list
// (batch: CSV export by date range): [from, to), combined with the status and
// type filters, and the total counts only the window.
func TestLiveInstanceRange(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	day := time.Date(2026, 10, 10, 0, 0, 0, 0, time.Local)
	rows := []struct {
		id, typ, status string
		at              time.Time
	}{
		{"ri-1", "token", "RUNNING", day.Add(-time.Second)},
		{"ri-2", "compute", "RUNNING", day},
		{"ri-3", "token", "RELEASED", day.Add(12 * time.Hour)},
		{"ri-4", "token", "RUNNING", day.Add(24*time.Hour - time.Second)},
		{"ri-5", "compute", "RUNNING", day.Add(24 * time.Hour)},
		{"ri-6", "token", "RUNNING", day.Add(72 * time.Hour)},
	}
	for _, r := range rows {
		if _, err := st.DB.Exec(`
			INSERT INTO resource_instance (instance_id, provisioning_id, tenant_id, sku_code, resource_type, status, created_at)
			VALUES (?, 'prov-range', 7, 'sku-x', ?, ?, ?)`, r.id, r.typ, r.status, r.at); err != nil {
			t.Fatal(err)
		}
	}

	s := NewStore(st.DB)
	check := func(name string, f ListFilter, want ...string) {
		t.Helper()
		f.TenantID = 7
		f.PageSize = 100
		items, total, err := s.ListInstances(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(items))
		for _, it := range items {
			got = append(got, it.InstanceID)
		}
		sort.Strings(got)
		if want == nil {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) || total != len(want) {
			t.Fatalf("%s: got %v (total %d), want %v", name, got, total, want)
		}
	}
	check("no window", ListFilter{}, "ri-1", "ri-2", "ri-3", "ri-4", "ri-5", "ri-6")
	check("one local day", ListFilter{From: day, To: day.Add(24 * time.Hour)}, "ri-2", "ri-3", "ri-4")
	check("from only", ListFilter{From: day}, "ri-2", "ri-3", "ri-4", "ri-5", "ri-6")
	check("to only is exclusive", ListFilter{To: day.Add(24 * time.Hour)}, "ri-1", "ri-2", "ri-3", "ri-4")
	check("from instant is inclusive", ListFilter{From: day.Add(12 * time.Hour), To: day.Add(13 * time.Hour)}, "ri-3")
	check("to instant is exclusive", ListFilter{From: day, To: day.Add(12 * time.Hour)}, "ri-2")
	check("with status", ListFilter{Status: "RUNNING", From: day, To: day.Add(48 * time.Hour)}, "ri-2", "ri-4", "ri-5")
	check("with type", ListFilter{ResourceType: "compute", From: day, To: day.Add(72 * time.Hour)}, "ri-2", "ri-5")
	check("empty", ListFilter{From: day.Add(240 * time.Hour)})

	// paging: the total is the window
	_, total, err := s.ListInstances(ctx, ListFilter{TenantID: 7, From: day, To: day.Add(72 * time.Hour), Page: 2, PageSize: 2})
	if err != nil || total != 4 {
		t.Fatalf("paged window: total %d err %v, want 4", total, err)
	}
}
