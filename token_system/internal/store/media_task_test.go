package store

import (
	"os"
	"testing"
	"time"
)

func TestListImageTasksCursor(t *testing.T) {
	dsn := os.Getenv("MYSQL_DSN")
	if dsn == "" {
		t.Skip("MYSQL_DSN not set")
	}
	st, err := Open(dsn)
	if err != nil {
		t.Skip(err.Error())
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	tenantID := time.Now().UnixNano()
	suffix := time.Now().UTC().Format("150405.000")
	idB := "b" + suffix
	idA := "a" + suffix
	idM := "m" + suffix
	t.Cleanup(func() {
		_, _ = st.DB.Exec(`DELETE FROM media_task WHERE tenant_id = ?`, tenantID)
	})
	for _, id := range []string{idB, idA, idM} {
		if err := st.InsertMediaTask(MediaTask{
			ID: id, RequestID: id, TenantID: tenantID, PublicModel: "img",
			Kind: "image", Status: "done", Prompt: "雨后",
			ResultJSON:   `{"size":"1:1","n":1,"reference_count":0,"files":[]}`,
			BillQuantity: "1", BillUnit: "image",
		}); err != nil {
			t.Fatal(err)
		}
	}
	stamp := time.Now().Truncate(time.Millisecond)
	if _, err := st.DB.Exec(`UPDATE media_task SET created_at = ? WHERE id = ? OR id = ?`, stamp, idB, idA); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE media_task SET created_at = ? WHERE id = ?`, stamp.Add(-time.Hour), idM); err != nil {
		t.Fatal(err)
	}
	all, err := st.ListImageTasks(tenantID, 0, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all[0].ID != idB || all[1].ID != idA || all[2].ID != idM {
		t.Fatalf("%v", idsOf(all))
	}
	page, err := st.ListImageTasks(tenantID, 10, stamp, idB)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 2 || page[0].ID != idA || page[1].ID != idM {
		t.Fatalf("%v", idsOf(page))
	}
	none, err := st.ListImageTasks(tenantID, 10, stamp.Add(-2*time.Hour), idM)
	if err != nil {
		t.Fatal(err)
	}
	if len(none) != 0 {
		t.Fatalf("%v", idsOf(none))
	}
	n, err := st.CountPendingReferences(tenantID)
	if err != nil || n != 0 {
		t.Fatalf("pending %d %v", n, err)
	}
}

func idsOf(rows []MediaTask) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}
