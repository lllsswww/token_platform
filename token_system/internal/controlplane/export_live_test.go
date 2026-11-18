//go:build live

package controlplane

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"token_system/internal/auth"
	"token_system/internal/objectstore"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (internal/testdb makes a database of its own):
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13330)/rx?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/controlplane -run TestExportTaskLive -v
func TestExportTaskLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 25; i++ {
		if _, err := st.CreateTenant(store.Tenant{Name: fmt.Sprintf("exp-keep-%02d", i), BillingCycle: "monthly"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.CreateTenant(store.Tenant{Name: "exp-drop", BillingCycle: "monthly"}); err != nil {
		t.Fatal(err)
	}

	prev := exportPageSize
	exportPageSize = 10
	t.Cleanup(func() { exportPageSize = prev })

	root := t.TempDir()
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 7, Name: "root", EmailStatus: "verified"},
		Capabilities: []string{"tenant.read", "audit.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	sessions := auth.NewMemoryStore(0)
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: sessions,
		Store:    st,
		Objects:  objectstore.NewFS(root),
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")

	listed := doJSON(r, http.MethodGet, "/api/v1/tenants?page=1&page_size=10&q=exp-keep", "", cks)
	var page struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 25 || len(page.Items) != 10 {
		t.Fatalf("the list itself spans pages: total %d, page %d", page.Total, len(page.Items))
	}

	post := func() map[string]any {
		t.Helper()
		w := doJSON(r, http.MethodPost, "/api/v1/exports", `{"kind":"tenant","filters":{"q":"exp-keep","page":"1"}}`, cks)
		if w.Code != http.StatusOK {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	first := post()
	second := post()
	id := int64(first["id"].(float64))
	if int64(second["id"].(float64)) != id {
		t.Fatalf("a second submit started another task: %v and %v", first["id"], second["id"])
	}
	if second["reused"] != true || first["status"] != "pending" {
		t.Fatalf("first %#v second %#v", first, second)
	}

	s.drainExports(context.Background())

	got := doJSON(r, http.MethodGet, fmt.Sprintf("/api/v1/exports/%d", id), "", cks)
	if got.Code != http.StatusOK {
		t.Fatalf("get: %d %s", got.Code, got.Body.String())
	}
	var task map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task["status"] != "succeeded" || int(task["row_count"].(float64)) != 25 {
		t.Fatalf("task %#v", task)
	}
	if strings.Contains(got.Body.String(), "object_key") || strings.Contains(got.Body.String(), "exports/"+fmt.Sprint(id)+".csv") {
		t.Fatalf("object key leaked: %s", got.Body.String())
	}

	file := func() []byte {
		t.Helper()
		w := doJSON(r, http.MethodGet, fmt.Sprintf("/api/v1/exports/%d/file", id), "", cks)
		if w.Code != http.StatusOK {
			t.Fatalf("file: %d %s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	a := file()
	b := file()
	if string(a) != string(b) {
		t.Fatal("downloading the same task twice returned different files")
	}
	if len(a) < 3 || a[0] != 0xEF || a[1] != 0xBB || a[2] != 0xBF {
		t.Fatal("CSV is missing the UTF-8 BOM")
	}
	text := string(a)
	if strings.Count(text, "\r\n") != 26 {
		t.Fatalf("want a header plus 25 rows, got %d lines", strings.Count(text, "\r\n"))
	}
	for i := 1; i <= 25; i++ {
		name := fmt.Sprintf("exp-keep-%02d", i)
		if !strings.Contains(text, name) {
			t.Fatalf("CSV missing %s", name)
		}
	}
	if strings.Contains(text, "exp-drop") {
		t.Fatal("CSV included a row outside the filter")
	}
	if n := countExportFiles(t, root); n != 1 {
		t.Fatalf("object store has %d csv files", n)
	}

	rows, err := st.DB.Query(`
		SELECT actor_user_id, target_id, result, CAST(after_json AS CHAR), CAST(created_at AS CHAR)
		FROM admin_audit WHERE action = 'export.create' AND result = 'ok' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	audited := 0
	for rows.Next() {
		var actor int64
		var target, result string
		var after, created sql.NullString
		if err := rows.Scan(&actor, &target, &result, &after, &created); err != nil {
			t.Fatal(err)
		}
		if actor != 7 || target != fmt.Sprint(id) || !created.Valid || created.String == "" {
			t.Fatalf("audit actor=%d target=%s created=%v", actor, target, created)
		}
		if !strings.Contains(after.String, "exp-keep") || !strings.Contains(after.String, "created_at") {
			t.Fatalf("audit after = %s", after.String)
		}
		audited++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if audited != 2 {
		t.Fatalf("both submits should be audited, got %d", audited)
	}

	bare := &Server{
		Auth:     s.Auth,
		Sessions: sessions,
		Store:    st,
	}
	br := bare.Engine()
	w := doJSON(br, http.MethodPost, "/api/v1/exports", `{"kind":"tenant","filters":{"q":"exp-keep"}}`, cks)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "OBJECT_STORE_NOT_CONFIGURED") || !strings.Contains(w.Body.String(), "对象存储") {
		t.Fatalf("missing object store: %d %s", w.Code, w.Body.String())
	}
	var status, key, code string
	if err := st.DB.QueryRow(`SELECT status, object_key, error_code FROM export_task ORDER BY id DESC LIMIT 1`).Scan(&status, &key, &code); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || key != "" || code != "OBJECT_STORE_NOT_CONFIGURED" {
		t.Fatalf("failed task status=%s key=%q code=%s", status, key, code)
	}
	if n := countExportFiles(t, root); n != 1 {
		t.Fatalf("a missing object store wrote a file: %d csv files", n)
	}
}

func countExportFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(strings.ToLower(d.Name()), ".csv") {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}
