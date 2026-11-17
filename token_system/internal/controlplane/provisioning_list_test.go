package controlplane

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
)

// provDriver answers the provisioning_job queries with a fixed table and
// records every query with its arguments, so the HTTP layer can be checked
// (tenant scoping, filter wiring, status codes) without a MySQL server.
type provDriver struct{}

type provConn struct{}

type provStmt struct{ query string }

type provRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type provCall struct {
	query string
	args  []driver.Value
}

var (
	provMu    sync.Mutex
	provCalls []provCall
)

func init() { sql.Register("cp-prov-canned", provDriver{}) }

func (provDriver) Open(string) (driver.Conn, error) { return provConn{}, nil }

func (provConn) Prepare(q string) (driver.Stmt, error) { return provStmt{query: q}, nil }
func (provConn) Close() error                          { return nil }
func (provConn) Begin() (driver.Tx, error)             { return nil, io.ErrUnexpectedEOF }

func (provStmt) Close() error  { return nil }
func (provStmt) NumInput() int { return -1 }
func (provStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

var jobCols = []string{"provisioning_id", "order_id", "tenant_id", "plan_json", "status", "retry_count", "rollback_reason", "started_at", "finished_at", "created_at", "updated_at", "cluster_ref"}

// provNamed makes jobRow put cluster names into every field a job can carry
// them in, to check what a tenant is shown.
var provNamed bool

func jobRow(id string, tenant int64, status string) []driver.Value {
	now := time.Now()
	if provNamed {
		return []driver.Value{id, "ord-" + id, tenant,
			`{"items":[{"sku_code":"gpu-4","spec":{"gpu_count":4,"cluster_ref":"secret-cluster"}}]}`,
			status, int64(0), "没有任何集群能提供存储。【集群明细】集群 secret-cluster 缺 存储", nil, nil, now, now, "secret-cluster"}
	}
	return []driver.Value{id, "ord-" + id, tenant, `{"items":[]}`, status, int64(0), "", nil, nil, now, now, ""}
}

func (s provStmt) Query(args []driver.Value) (driver.Rows, error) {
	provMu.Lock()
	provCalls = append(provCalls, provCall{query: strings.Join(strings.Fields(s.query), " "), args: append([]driver.Value(nil), args...)})
	provMu.Unlock()
	q := strings.Join(strings.Fields(s.query), " ")
	switch {
	case strings.Contains(q, "SELECT COUNT(*) FROM provisioning_job"):
		return &provRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(137)}}}, nil
	case strings.Contains(q, "GROUP BY status"):
		return &provRows{cols: []string{"status", "count"}, rows: [][]driver.Value{
			{"ACTIVE", int64(100)}, {"FAILED", int64(7)}, {"PROVISIONING", int64(2)}, {"PENDING", int64(1)},
		}}, nil
	case strings.Contains(q, "FROM provisioning_job WHERE provisioning_id = ?"):
		switch args[0] {
		case "job-9":
			return &provRows{cols: jobCols, rows: [][]driver.Value{jobRow("job-9", 9, "FAILED")}}, nil
		case "job-5":
			return &provRows{cols: jobCols, rows: [][]driver.Value{jobRow("job-5", 5, "FAILED")}}, nil
		}
		return &provRows{cols: jobCols}, nil
	case strings.Contains(q, "FROM provisioning_job"):
		return &provRows{cols: jobCols, rows: [][]driver.Value{jobRow("job-a", 9, "FAILED"), jobRow("job-b", 9, "ACTIVE")}}, nil
	}
	return &provRows{cols: []string{}}, nil
}

func (r *provRows) Columns() []string { return r.cols }
func (r *provRows) Close() error      { return nil }
func (r *provRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

// provServer returns a request function that goes through the real router and
// middleware with the given identity.
func provServer(t *testing.T, scope auth.DataScope) func(path string) (int, map[string]any) {
	t.Helper()
	provMu.Lock()
	provCalls = nil
	provMu.Unlock()
	db, err := sql.Open("cp-prov-canned", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"provisioning.read"},
		DataScope:    scope,
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Catalog:  catalog.NewService(catalog.NewStore(db)),
	}
	r := s.Engine()
	entry := "console"
	if scope.Type == "tenant" {
		entry = "portal"
	}
	cks := loginEntry(t, r, "root", "secret1", entry)
	return func(path string) (int, map[string]any) {
		w := doJSON(r, http.MethodGet, path, "", cks)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
}

// lastJobList returns the recorded SELECT that fetches job rows (not the count).
func lastJobList(t *testing.T) provCall {
	t.Helper()
	provMu.Lock()
	defer provMu.Unlock()
	for i := len(provCalls) - 1; i >= 0; i-- {
		q := provCalls[i].query
		if strings.Contains(q, "FROM provisioning_job WHERE") && strings.Contains(q, "ORDER BY") {
			return provCalls[i]
		}
	}
	t.Fatalf("no job list query recorded: %v", provCalls)
	return provCall{}
}

func TestListProvisioningEchoesPageAndWiresFilters(t *testing.T) {
	get := provServer(t, auth.DataScope{Type: "platform"})
	qs := url.Values{
		"status":    {"FAILED,PARTIAL"},
		"tenant_id": {"9"},
		"q":         {"ord_1"},
		"from":      {"2026-11-01T00:00:00Z"},
		"to":        {"2026-11-08"},
		"page":      {"3"},
		"page_size": {"500"},
	}
	code, body := get("/api/v1/provisioning?" + qs.Encode())
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	if asInt(t, body["total"]) != 137 || asInt(t, body["page"]) != 3 || asInt(t, body["page_size"]) != 200 {
		t.Fatalf("total/page/page_size = %v/%v/%v (page_size 500 must be clamped to 200)", body["total"], body["page"], body["page_size"])
	}
	if len(body["items"].([]any)) != 2 {
		t.Fatalf("items: %v", body["items"])
	}

	call := lastJobList(t)
	for _, want := range []string{"tenant_id = ?", "status IN (?,?)", "created_at >= ?", "created_at < ?", "ESCAPE '!'"} {
		if !strings.Contains(call.query, want) {
			t.Errorf("query lacks %q: %s", want, call.query)
		}
	}
	if call.args[0] != int64(9) || call.args[1] != "FAILED" || call.args[2] != "PARTIAL" {
		t.Errorf("args: %v", call.args)
	}
	if call.args[len(call.args)-1] != int64(400) { // OFFSET = (3-1) * 200
		t.Errorf("offset arg: %v", call.args[len(call.args)-1])
	}
	// "to" given as a date covers that whole day: the bound is the next midnight.
	to, ok := call.args[4].(time.Time)
	if !ok || to.Day() != 9 || to.Month() != time.November || to.Hour() != 0 {
		t.Errorf("to bound %v, want 2026-11-09 00:00 local", call.args[4])
	}
	if got := call.args[5]; got != "%ord!_1%" {
		t.Errorf("search arg %v, want the underscore escaped", got)
	}
}

func TestListProvisioningPageDefaults(t *testing.T) {
	get := provServer(t, auth.DataScope{Type: "platform"})
	code, body := get("/api/v1/provisioning")
	if code != http.StatusOK || asInt(t, body["page"]) != 1 || asInt(t, body["page_size"]) != 50 {
		t.Fatalf("status %d page/page_size = %v/%v, want 1/50 (the old default)", code, body["page"], body["page_size"])
	}
	call := lastJobList(t)
	if !strings.Contains(call.query, "FROM provisioning_job WHERE 1=1 ORDER BY") {
		t.Fatalf("an unfiltered request must add no condition: %s", call.query)
	}
}

func TestListProvisioningRejectsBadTime(t *testing.T) {
	get := provServer(t, auth.DataScope{Type: "platform"})
	for _, qs := range []string{
		"from=yesterday",
		"to=2026-13-40",
		"from=2026-11-08&to=2026-11-01",
		"from=2026-11-08T00:00:00Z&to=2026-11-08T00:00:00Z",
	} {
		code, body := get("/api/v1/provisioning?" + qs)
		if code != http.StatusBadRequest || body["code"] != "INVALID_FILTER" {
			t.Errorf("%s: status %d body %v, want 400 INVALID_FILTER", qs, code, body)
		}
	}
}

// A tenant session is pinned to its own tenant whatever the query says.
func TestTenantSeesOnlyOwnProvisioning(t *testing.T) {
	tid := int64(9)
	get := provServer(t, auth.DataScope{Type: "tenant", TenantID: &tid})

	code, _ := get("/api/v1/provisioning?tenant_id=5")
	if code != http.StatusOK {
		t.Fatalf("list status %d", code)
	}
	call := lastJobList(t)
	if !strings.Contains(call.query, "tenant_id = ?") || call.args[0] != int64(9) {
		t.Fatalf("a tenant session must be filtered to tenant 9, got %s %v", call.query, call.args)
	}
	for _, a := range call.args {
		if a == int64(5) {
			t.Fatalf("the tenant_id=5 from the query string reached SQL: %v", call.args)
		}
	}

	if code, body := get("/api/v1/provisioning/job-5"); code != http.StatusForbidden {
		t.Fatalf("detail of another tenant's job: status %d body %v, want 403", code, body)
	}
	if code, body := get("/api/v1/provisioning/job-9"); code != http.StatusOK || body["provisioning_id"] != "job-9" {
		t.Fatalf("detail of own job: status %d body %v", code, body)
	}
}

func TestProvisioningStatsIsFullTableAndScoped(t *testing.T) {
	get := provServer(t, auth.DataScope{Type: "platform"})
	code, body := get("/api/v1/provisioning/stats?page=2&page_size=5&status=FAILED")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	if asInt(t, body["total"]) != 110 {
		t.Fatalf("total %v, want 110", body["total"])
	}
	by := body["by_status"].(map[string]any)
	want := map[string]int{"PENDING": 1, "PROVISIONING": 2, "ACTIVE": 100, "FAILED": 7, "ROLLED_BACK": 0, "PARTIAL": 0}
	for k, v := range want {
		if asInt(t, by[k]) != v {
			t.Errorf("by_status[%s] = %v, want %d (every status must be present)", k, by[k], v)
		}
	}
	provMu.Lock()
	last := provCalls[len(provCalls)-1]
	provMu.Unlock()
	if strings.Contains(last.query, "WHERE") || strings.Contains(last.query, "LIMIT") {
		t.Fatalf("platform stats must scan the whole table, ignoring page and filters: %s", last.query)
	}

	tid := int64(9)
	getTenant := provServer(t, auth.DataScope{Type: "tenant", TenantID: &tid})
	if code, _ := getTenant("/api/v1/provisioning/stats?tenant_id=5"); code != http.StatusOK {
		t.Fatalf("tenant stats status %d", code)
	}
	provMu.Lock()
	last = provCalls[len(provCalls)-1]
	provMu.Unlock()
	if !strings.Contains(last.query, "WHERE tenant_id = ?") || len(last.args) != 1 || last.args[0] != int64(9) {
		t.Fatalf("a tenant's stats must be limited to its own tenant: %s %v", last.query, last.args)
	}
}

func TestProvisioningStatsNeedsCapability(t *testing.T) {
	provMu.Lock()
	provCalls = nil
	provMu.Unlock()
	db, _ := sql.Open("cp-prov-canned", "")
	defer db.Close()
	ident := auth.Identity{
		User: auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"}, Roles: []string{"platform_admin"},
		Capabilities: []string{"price.read"}, DataScope: auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Catalog:  catalog.NewService(catalog.NewStore(db)),
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	if w := doJSON(r, http.MethodGet, "/api/v1/provisioning/stats", "", cks); w.Code != http.StatusForbidden {
		t.Fatalf("status %d, want 403 without provisioning.read", w.Code)
	}
}
