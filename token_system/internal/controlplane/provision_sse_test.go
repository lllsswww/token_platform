package controlplane

import (
	"bufio"
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

// sseDriver answers the two queries the event stream makes and records them.
type sseDriver struct{}
type sseConn struct{}
type sseStmt struct{ query string }
type sseRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type sseCall struct {
	query string
	args  []driver.Value
}

var (
	sseMu    sync.Mutex
	sseCalls []sseCall

	sseCursorAt = time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC)
	sseChangeAt = time.Date(2026, 11, 18, 1, 0, 1, 0, time.UTC)
)

func init() { sql.Register("cp-sse-canned", sseDriver{}) }

func (sseDriver) Open(string) (driver.Conn, error) { return sseConn{}, nil }
func (sseConn) Prepare(q string) (driver.Stmt, error) {
	return sseStmt{query: q}, nil
}
func (sseConn) Close() error              { return nil }
func (sseConn) Begin() (driver.Tx, error) { return nil, io.ErrUnexpectedEOF }
func (sseStmt) Close() error              { return nil }
func (sseStmt) NumInput() int             { return -1 }
func (sseStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func (s sseStmt) Query(args []driver.Value) (driver.Rows, error) {
	q := strings.Join(strings.Fields(s.query), " ")
	sseMu.Lock()
	sseCalls = append(sseCalls, sseCall{query: q, args: append([]driver.Value(nil), args...)})
	sseMu.Unlock()
	switch {
	case strings.Contains(q, "ORDER BY updated_at DESC"):
		return &sseRows{
			cols: []string{"updated_at", "provisioning_id"},
			rows: [][]driver.Value{{sseCursorAt, "job-old"}},
		}, nil
	case strings.Contains(q, "updated_at > ?"):
		return &sseRows{
			cols: []string{"provisioning_id", "tenant_id", "status", "updated_at"},
			rows: [][]driver.Value{{"job-new", int64(9), "ACTIVE", sseChangeAt}},
		}, nil
	default:
		return &sseRows{cols: []string{}}, nil
	}
}

func (r *sseRows) Columns() []string { return r.cols }
func (r *sseRows) Close() error      { return nil }
func (r *sseRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func sseQueries() []sseCall {
	sseMu.Lock()
	defer sseMu.Unlock()
	out := make([]sseCall, len(sseCalls))
	copy(out, sseCalls)
	return out
}

func sseEngine(t *testing.T, scope auth.DataScope, interval time.Duration) (*gin.Engine, []*http.Cookie) {
	t.Helper()
	return sseEngineCaps(t, scope, interval, []string{"provisioning.read"})
}

func sseEngineCaps(t *testing.T, scope auth.DataScope, interval time.Duration, caps []string) (*gin.Engine, []*http.Cookie) {
	t.Helper()
	sseMu.Lock()
	sseCalls = nil
	sseMu.Unlock()
	db, err := sql.Open("cp-sse-canned", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: caps,
		DataScope:    scope,
	}
	s := &Server{
		Auth:                 &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions:             auth.NewMemoryStore(time.Hour),
		Catalog:              catalog.NewService(catalog.NewStore(db)),
		ProvisionSSEInterval: interval,
	}
	r := s.Engine()
	entry := "console"
	if scope.Type == "tenant" {
		entry = "portal"
	}
	return r, loginEntry(t, r, "root", "secret1", entry)
}

func TestParseProvisionSSEInterval(t *testing.T) {
	if ParseProvisionSSEInterval("") != 0 || ParseProvisionSSEInterval("nope") != 0 {
		t.Fatal("empty or unparsable must keep the default")
	}
	if ParseProvisionSSEInterval("0") != -1 || ParseProvisionSSEInterval("off") != -1 {
		t.Fatal("0 and off must disable")
	}
	if ParseProvisionSSEInterval("250ms") != 250*time.Millisecond {
		t.Fatal("duration")
	}
}

func TestProvisioningEventsDisabledIsJSON(t *testing.T) {
	r, cks := sseEngine(t, auth.DataScope{Type: "platform"}, -1)
	w := doJSON(r, http.MethodGet, "/api/v1/provisioning/events", "", cks)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "SSE_DISABLED") || !strings.Contains(w.Body.String(), `"error"`) {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Header().Get("Content-Type"), "text/event-stream") {
		t.Fatal("a disabled stream must be a JSON error, not an event stream")
	}
}

func TestProvisioningEventsRequiresLoginAndCap(t *testing.T) {
	r, _ := sseEngine(t, auth.DataScope{Type: "platform"}, -1)
	w := doJSON(r, http.MethodGet, "/api/v1/provisioning/events", "", nil)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no cookie: %d %s", w.Code, w.Body.String())
	}
	// Interval is off so a missing capability check fails as 404 instead of
	// holding the test open on a stream.
	r, cks := sseEngineCaps(t, auth.DataScope{Type: "platform"}, -1, []string{"sku.read"})
	w = doJSON(r, http.MethodGet, "/api/v1/provisioning/events", "", cks)
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing cap: %d %s", w.Code, w.Body.String())
	}
}

func TestProvisioningEventsRejectsBadSince(t *testing.T) {
	r, cks := sseEngine(t, auth.DataScope{Type: "platform"}, 20*time.Millisecond)
	w := doJSON(r, http.MethodGet, "/api/v1/provisioning/events?since=yesterday", "", cks)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "INVALID_FILTER") {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	for _, call := range sseQueries() {
		if strings.Contains(call.query, "provisioning_job") {
			t.Fatalf("a bad since must not query jobs: %s", call.query)
		}
	}
}

func TestProvisioningEventsPushesStatus(t *testing.T) {
	r, cks := sseEngine(t, auth.DataScope{Type: "platform"}, 20*time.Millisecond)
	body := readEventStream(t, r, cks, "/api/v1/provisioning/events", "event: job")
	if !strings.Contains(body, "event: ready") || !strings.Contains(body, `"provisioning_id":"job-new"`) || !strings.Contains(body, `"status":"ACTIVE"`) {
		t.Fatalf("stream:\n%s", body)
	}
	if strings.Contains(body, "rollback") || strings.Contains(body, "cluster") {
		t.Fatalf("the event must not carry the job body:\n%s", body)
	}
	var change sseCall
	for _, call := range sseQueries() {
		if strings.Contains(call.query, "updated_at > ?") {
			change = call
		}
		if strings.Contains(call.query, "tenant_id = ?") {
			t.Fatalf("a platform stream must not pin a tenant: %s", call.query)
		}
	}
	if change.query == "" {
		t.Fatal("no change query")
	}
}

func TestProvisioningEventsSinceIsTheCursor(t *testing.T) {
	r, cks := sseEngine(t, auth.DataScope{Type: "platform"}, 20*time.Millisecond)
	readEventStream(t, r, cks, "/api/v1/provisioning/events?since=2026-11-18T01:02:03Z", "event: job")
	for _, call := range sseQueries() {
		if strings.Contains(call.query, "ORDER BY updated_at DESC") {
			t.Fatal("an explicit since must not read the latest row")
		}
	}
	var change sseCall
	for _, call := range sseQueries() {
		if strings.Contains(call.query, "updated_at > ?") {
			change = call
			break
		}
	}
	got, ok := change.args[0].(time.Time)
	if !ok || !got.Equal(time.Date(2026, 11, 18, 1, 2, 3, 0, time.UTC)) {
		t.Fatalf("cursor arg %v", change.args)
	}
}

func TestProvisioningEventsTenantIsScoped(t *testing.T) {
	tid := int64(9)
	r, cks := sseEngine(t, auth.DataScope{Type: "tenant", TenantID: &tid}, 20*time.Millisecond)
	readEventStream(t, r, cks, "/api/v1/provisioning/events", "event: ready")
	var scoped int
	for _, call := range sseQueries() {
		if !strings.Contains(call.query, "FROM provisioning_job") {
			continue
		}
		if !strings.Contains(call.query, "tenant_id = ?") {
			t.Fatalf("tenant stream query is not scoped: %s", call.query)
		}
		found := false
		for _, a := range call.args {
			if a == int64(9) {
				found = true
			}
			if a == int64(5) {
				t.Fatalf("another tenant reached SQL: %v", call.args)
			}
		}
		if !found {
			t.Fatalf("tenant 9 missing from args: %v", call.args)
		}
		scoped++
	}
	if scoped == 0 {
		t.Fatal("no job query")
	}
}

func readEventStream(t *testing.T, h http.Handler, cks []*http.Cookie, path, until string) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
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
		buf := make([]byte, 512)
		n, _ := res.Body.Read(buf)
		t.Fatalf("content-type %q status %d body %s", ct, res.StatusCode, buf[:n])
	}
	rd := bufio.NewReader(res.Body)
	var b strings.Builder
	tmp := make([]byte, 256)
	for !strings.Contains(b.String(), until) {
		n, err := rd.Read(tmp)
		if n > 0 {
			b.Write(tmp[:n])
		}
		if err != nil {
			t.Fatalf("stream ended before %q: %v\n%s", until, err, b.String())
		}
	}
	cancel()
	return b.String()
}
