package controlplane

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/inventory"
	"token_system/internal/store"
)

// cannedDriver answers the handful of inventory and pool queries with fixed
// rows, so the summary and pool endpoints can run without MySQL.
type cannedDriver struct{}

type cannedConn struct{}

type cannedStmt struct{ query string }

type cannedRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type cannedTx struct{}

var (
	cannedMu     sync.Mutex
	cannedNow    time.Time
	cannedFailOn string // substring of a query that must fail
)

func init() { sql.Register("cp-inventory-canned", cannedDriver{}) }

func (cannedDriver) Open(string) (driver.Conn, error) { return cannedConn{}, nil }

func (cannedConn) Prepare(q string) (driver.Stmt, error) { return cannedStmt{query: q}, nil }
func (cannedConn) Close() error                          { return nil }
func (cannedConn) Begin() (driver.Tx, error)             { return cannedTx{}, nil }

func (cannedTx) Commit() error   { return nil }
func (cannedTx) Rollback() error { return nil }

func (cannedStmt) Close() error  { return nil }
func (cannedStmt) NumInput() int { return -1 }
func (cannedStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func (s cannedStmt) Query(args []driver.Value) (driver.Rows, error) {
	cannedMu.Lock()
	now, failOn := cannedNow, cannedFailOn
	cannedMu.Unlock()
	if failOn != "" && strings.Contains(s.query, failOn) {
		return nil, io.ErrUnexpectedEOF
	}
	q := strings.Join(strings.Fields(s.query), " ")
	switch {
	case strings.Contains(q, "FROM cluster_storage"):
		return &cannedRows{
			cols: []string{"id", "cluster_ref", "storage_class", "protocol", "fabric", "network_id", "endpoint", "capacity_total_gb", "capacity_free_gb", "throughput_mbps", "replication", "encrypted", "reachable", "observed_at", "accounting", "overcommit_ratio"},
			rows: [][]driver.Value{
				{int64(7), "c1", "vast", "nfs", "", "", "10.0.0.1", int64(5000), int64(1000), int64(8000), int64(3), int64(1), int64(1), now.Add(-12 * time.Second), "observed", 1.0},
				{int64(8), "c1", "old", "nfs", "", "", "10.0.0.2", int64(100), int64(50), int64(100), int64(1), int64(0), int64(1), now.Add(-10 * time.Minute), "observed", 1.0},
			},
		}, nil
	case strings.Contains(q, "FROM cluster_network"):
		return &cannedRows{
			cols: []string{"id", "cluster_ref", "fabric", "network_id", "bandwidth_mbps", "healthy", "observed_at", "accounting", "overcommit_ratio"},
			rows: [][]driver.Value{
				{int64(4), "c1", "ib", "pk1", int64(10000), int64(1), now.Add(-5 * time.Second), "observed", 1.0},
			},
		}, nil
	case strings.Contains(q, "FROM cluster_gpu") && strings.Contains(q, "GROUP BY"):
		return &cannedRows{
			cols: []string{"cluster_ref", "model", "observed_at"},
			rows: [][]driver.Value{{"c1", "A100", now.Add(-3 * time.Second)}},
		}, nil
	case strings.Contains(q, "FROM cluster_gpu"):
		return &cannedRows{
			cols: []string{"id", "cluster_ref", "node_name", "device_uuid", "model", "memory_gb", "status", "mig_profile", "observed_at"},
			rows: [][]driver.Value{
				{int64(1), "c1", "node-a", "g1", "A100", int64(80), "idle", "", now.Add(-3 * time.Second)},
				{int64(2), "c1", "node-a", "g2", "A100", int64(80), "allocated", "", now.Add(-3 * time.Second)},
				{int64(3), "c1", "node-b", "g3", "A100", int64(80), "idle", "", now.Add(-3 * time.Second)},
			},
		}, nil
	case strings.Contains(q, "FROM inventory_hold"):
		kind, _ := args[0].(string)
		rows := [][]driver.Value{}
		switch kind {
		case inventory.KindStorage:
			rows = [][]driver.Value{
				{"i-1", kind, int64(7), int64(150)},
				{"i-2", kind, int64(7), int64(50)},
			}
		case inventory.KindNetwork:
			rows = [][]driver.Value{{"i-3", kind, int64(4), int64(2500)}}
		}
		return &cannedRows{cols: []string{"holder", "kind", "target_id", "amount"}, rows: rows}, nil
	case strings.Contains(q, "FROM compute_pool"):
		return &cannedRows{
			cols: []string{"id", "name", "cluster_ref", "gpu_type", "capacity", "idle_ttl_sec", "status", "created_at", "updated_at", "used"},
			rows: [][]driver.Value{
				{int64(1), "reported-pool", "c1", "a100", int64(2), int64(0), "active", now, now, int64(1)},
				{int64(2), "manual-pool", "c1", "H100", int64(4), int64(0), "active", now, now, int64(0)},
				{int64(3), "other-cluster", "c2", "A100", int64(4), int64(0), "active", now, now, int64(0)},
			},
		}, nil
	}
	return &cannedRows{cols: []string{}}, nil
}

func (r *cannedRows) Columns() []string { return r.cols }
func (r *cannedRows) Close() error      { return nil }
func (r *cannedRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func cannedServer(t *testing.T, caps []string, scope auth.DataScope) (*Server, func(method, path string) (int, map[string]any)) {
	t.Helper()
	cannedMu.Lock()
	cannedNow = time.Now()
	cannedFailOn = ""
	cannedMu.Unlock()
	db, err := sql.Open("cp-inventory-canned", "")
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
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    &store.Store{DB: db},
	}
	r := s.Engine()
	entry := "console"
	if scope.Type == "tenant" {
		entry = "portal"
	}
	cks := loginEntry(t, r, "root", "secret1", entry)
	return s, func(method, path string) (int, map[string]any) {
		w := doJSON(r, method, path, "", cks)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
}

func asInt(t *testing.T, v any) int {
	t.Helper()
	f, ok := v.(float64)
	if !ok {
		t.Fatalf("not a number: %#v", v)
	}
	return int(f)
}

func TestInventorySummaryEndpoint(t *testing.T) {
	_, get := cannedServer(t, []string{"compute.pool.read"}, auth.DataScope{Type: "platform"})
	code, body := get(http.MethodGet, "/api/v1/compute/inventory/summary")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	if asInt(t, body["max_age_sec"]) != 60 || asInt(t, body["watermark_pct"]) != 10 {
		t.Fatalf("max_age_sec/watermark_pct = %v/%v", body["max_age_sec"], body["watermark_pct"])
	}

	storage := body["storage"].([]any)
	if len(storage) != 2 {
		t.Fatalf("storage rows: %v", storage)
	}
	// c1/old sorts before c1/vast
	old, vast := storage[0].(map[string]any), storage[1].(map[string]any)
	// free 1000, holds 150+50, watermark 10% = 100 -> 700 sellable
	if asInt(t, vast["capacity_free_gb"]) != 1000 || asInt(t, vast["reserved_gb"]) != 200 || asInt(t, vast["watermark_gb"]) != 100 || asInt(t, vast["sellable_gb"]) != 700 {
		t.Fatalf("vast row: %v", vast)
	}
	if vast["fresh"] != true || vast["state"] != "ok" || asInt(t, vast["age_sec"]) < 12 {
		t.Fatalf("vast freshness: %v", vast)
	}
	if old["fresh"] != false || old["state"] != "stale" || asInt(t, old["sellable_gb"]) != 0 {
		t.Fatalf("stale row must be unsellable: %v", old)
	}

	network := body["network"].([]any)[0].(map[string]any)
	if asInt(t, network["reserved_mbps"]) != 2500 || asInt(t, network["watermark_mbps"]) != 1000 || asInt(t, network["sellable_mbps"]) != 6500 {
		t.Fatalf("network row: %v", network)
	}

	gpu := body["gpu"].(map[string]any)
	if asInt(t, gpu["total"]) != 3 || asInt(t, gpu["idle"]) != 2 || asInt(t, gpu["allocated"]) != 1 || asInt(t, gpu["sellable"]) != 2 {
		t.Fatalf("gpu totals: %v", gpu)
	}
	groups := gpu["groups"].([]any)
	if len(groups) != 2 || groups[0].(map[string]any)["node_name"] != "node-a" || asInt(t, groups[0].(map[string]any)["idle"]) != 1 {
		t.Fatalf("gpu groups: %v", groups)
	}
}

func TestInventorySummaryNeedsCapabilityAndPlatform(t *testing.T) {
	_, get := cannedServer(t, []string{"price.read"}, auth.DataScope{Type: "platform"})
	if code, _ := get(http.MethodGet, "/api/v1/compute/inventory/summary"); code != http.StatusForbidden {
		t.Fatalf("without compute.pool.read: status %d, want 403", code)
	}
	tid := int64(9)
	_, tenantGet := cannedServer(t, []string{"compute.pool.read"}, auth.DataScope{Type: "tenant", TenantID: &tid})
	code, body := tenantGet(http.MethodGet, "/api/v1/compute/inventory/summary")
	if code != http.StatusForbidden || !strings.Contains(body["error"].(string), "platform session required") {
		t.Fatalf("tenant session: status %d body %v", code, body)
	}
}

func TestInventorySummaryDoesNotLeakDatabaseErrors(t *testing.T) {
	_, get := cannedServer(t, []string{"compute.pool.read"}, auth.DataScope{Type: "platform"})
	cannedMu.Lock()
	cannedFailOn = "inventory_hold"
	cannedMu.Unlock()
	code, body := get(http.MethodGet, "/api/v1/compute/inventory/summary")
	if code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", code)
	}
	if strings.Contains(strings.ToLower(body["error"].(string)), "eof") || body["request_id"] == "" {
		t.Fatalf("error body leaks internals or lacks request_id: %v", body)
	}
}

func TestComputePoolsReportFlagMatchesReconcile(t *testing.T) {
	_, get := cannedServer(t, []string{"compute.pool.read"}, auth.DataScope{Type: "platform"})
	code, body := get(http.MethodGet, "/api/v1/compute/pools")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	byName := map[string]map[string]any{}
	for _, it := range body["items"].([]any) {
		m := it.(map[string]any)
		byName[m["name"].(string)] = m
	}
	// cluster and model match without regard to case ("a100" vs "A100")
	if p := byName["reported-pool"]; p["reported"] != true || p["reported_at"] == nil || p["reported_at"] == "" {
		t.Fatalf("reported-pool: %v", p)
	}
	// same cluster, other model; and same model, other cluster
	if p := byName["manual-pool"]; p["reported"] != false || p["reported_at"] != nil {
		t.Fatalf("manual-pool: %v", p)
	}
	if p := byName["other-cluster"]; p["reported"] != false {
		t.Fatalf("other-cluster: %v", p)
	}
}

func TestComputePoolsStillListWhenCoverageCannotBeRead(t *testing.T) {
	_, get := cannedServer(t, []string{"compute.pool.read"}, auth.DataScope{Type: "platform"})
	cannedMu.Lock()
	cannedFailOn = "GROUP BY"
	cannedMu.Unlock()
	code, body := get(http.MethodGet, "/api/v1/compute/pools")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	items := body["items"].([]any)
	if len(items) != 3 {
		t.Fatalf("items: %v", items)
	}
	for _, it := range items {
		if it.(map[string]any)["reported"] != false {
			t.Fatalf("unreadable coverage must read as not reported: %v", it)
		}
	}
}

func TestWithCoverage(t *testing.T) {
	at := time.Date(2026, 11, 12, 1, 2, 3, 0, time.FixedZone("x", 8*3600))
	cover := map[string]time.Time{inventory.CoverageKey("c1", "A100"): at}
	got := withCoverage(poolDTO{ClusterRef: " C1", GPUType: "a100 "}, cover)
	if !got.Reported || got.ReportedAt != "2026-11-11T17:02:03Z" {
		t.Fatalf("%+v", got)
	}
	if got := withCoverage(poolDTO{ClusterRef: "c1", GPUType: "H100"}, cover); got.Reported || got.ReportedAt != "" {
		t.Fatalf("%+v", got)
	}
	if got := withCoverage(poolDTO{ClusterRef: "c1", GPUType: "A100"}, nil); got.Reported {
		t.Fatalf("nil coverage: %+v", got)
	}
}
