//go:build live

package controlplane

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server. The database name in MYSQL_DSN is only a prefix;
// testdb creates a fresh database and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:3307)/token_gw?parseTime=true&charset=utf8mb4&loc=Local&multiStatements=true'
//	go test -tags live ./internal/controlplane -run TestProvisioningEventsLive -v
//
// Proves the tail the canned driver cannot: MySQL's ON UPDATE timestamp moves
// a PROVISIONING row past the cursor, the index exists after two migrates, and
// the SSE handler writes that new status.
func TestProvisioningEventsLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	if err := st.Migrate(); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	var indexes int
	if err := st.DB.QueryRow(`
		SELECT COUNT(*) FROM information_schema.STATISTICS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'provisioning_job' AND INDEX_NAME = 'idx_provisioning_updated'`).Scan(&indexes); err != nil {
		t.Fatal(err)
	}
	if indexes == 0 {
		t.Fatal("idx_provisioning_updated missing after migrate")
	}

	ctx := context.Background()
	past := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	insert := func(id, order string, tenant int64, status string) {
		t.Helper()
		if _, err := st.DB.ExecContext(ctx, `
			INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, updated_at)
			VALUES (?, ?, ?, '{}', ?, ?)`, id, order, tenant, status, past); err != nil {
			t.Fatal(err)
		}
	}
	insert("prov-sse-run", "ord-sse-run", 9, "PROVISIONING")
	insert("prov-sse-other", "ord-sse-other", 5, "ACTIVE")

	cat := catalog.NewStore(st.DB)
	cursorAt, cursorID, err := cat.LatestJobCursor(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cursorID == "" {
		t.Fatal("cursor is empty on a table that has rows")
	}
	before, err := cat.JobsChangedSince(ctx, cursorAt, cursorID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 0 {
		t.Fatalf("nothing changed yet, got %+v", before)
	}

	if _, err := st.DB.ExecContext(ctx, `UPDATE provisioning_job SET status = 'ACTIVE' WHERE provisioning_id = 'prov-sse-run'`); err != nil {
		t.Fatal(err)
	}
	after, err := cat.JobsChangedSince(ctx, cursorAt, cursorID, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 || after[0].ProvisioningID != "prov-sse-run" || after[0].Status != "ACTIVE" || after[0].TenantID != 9 {
		t.Fatalf("tail: %+v", after)
	}
	if !after[0].UpdatedAt.After(cursorAt) {
		t.Fatalf("updated_at %s did not move past cursor %s", after[0].UpdatedAt, cursorAt)
	}
	scoped, err := cat.JobsChangedSince(ctx, cursorAt, cursorID, 5, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped) != 0 {
		t.Fatalf("tenant 5 must not see tenant 9's change: %+v", scoped)
	}

	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:                 &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions:             auth.NewMemoryStore(time.Hour),
		Store:                st,
		Catalog:              catalog.NewService(cat),
		ProvisionSSEInterval: 50 * time.Millisecond,
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)

	reqCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, srv.URL+"/api/v1/provisioning/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, ck := range cks {
		req.AddCookie(ck)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); !strings.Contains(ct, "text/event-stream") {
		t.Fatalf("content-type %q", ct)
	}

	// The cursor is the row we just moved. Touch it again so the open stream,
	// which started after that move, still has something new to report.
	got := make(chan string, 1)
	go func() {
		rd := bufio.NewReader(res.Body)
		var b strings.Builder
		buf := make([]byte, 512)
		bumped := false
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				b.Write(buf[:n])
				text := b.String()
				if !bumped && strings.Contains(text, "event: ready") {
					bumped = true
					_, _ = st.DB.Exec(`UPDATE provisioning_job SET status = 'FAILED', rollback_reason = 'live' WHERE provisioning_id = 'prov-sse-run'`)
				}
				if strings.Contains(text, `"status":"FAILED"`) && strings.Contains(text, `"provisioning_id":"prov-sse-run"`) {
					got <- text
					return
				}
			}
			if err != nil {
				got <- b.String() + "\nERR " + err.Error()
				return
			}
		}
	}()
	select {
	case text := <-got:
		if !strings.Contains(text, `"status":"FAILED"`) || !strings.Contains(text, "prov-sse-run") {
			t.Fatalf("stream:\n%s", text)
		}
		if strings.Contains(text, "rollback") || strings.Contains(text, "prov-sse-other") {
			t.Fatalf("stream leaked a reason or the other job:\n%s", text)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for the FAILED event")
	}
}
