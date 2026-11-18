package controlplane

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
)

// poolAuditDriver serves GetComputePool / UpdateComputePool / GPUCoverage
// from one in-memory pool, so a capacity or status change can be audited
// without MySQL.
type poolAuditDriver struct{}

type poolAuditConn struct{}

type poolAuditStmt struct{ query string }

type poolAuditRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type poolAuditResult struct{ n int64 }

type poolState struct {
	id                         int64
	name, cluster, gpu, status string
	capacity, idle, used       int64
	created, updated           time.Time
	updates                    int
}

var (
	poolAuditMu sync.Mutex
	poolAuditDB poolState
)

func init() { sql.Register("cp-pool-audit", poolAuditDriver{}) }

func (poolAuditDriver) Open(string) (driver.Conn, error) { return poolAuditConn{}, nil }

func (poolAuditConn) Prepare(q string) (driver.Stmt, error) { return poolAuditStmt{query: q}, nil }
func (poolAuditConn) Close() error                          { return nil }
func (poolAuditConn) Begin() (driver.Tx, error)             { return poolAuditTx{}, nil }

type poolAuditTx struct{}

func (poolAuditTx) Commit() error   { return nil }
func (poolAuditTx) Rollback() error { return nil }

func (poolAuditStmt) Close() error  { return nil }
func (poolAuditStmt) NumInput() int { return -1 }

func (s poolAuditStmt) Exec(args []driver.Value) (driver.Result, error) {
	q := strings.Join(strings.Fields(s.query), " ")
	if !strings.Contains(q, "UPDATE compute_pool") {
		return nil, fmt.Errorf("pool-audit driver: unexpected exec: %s", q)
	}
	if len(args) != 7 {
		return nil, fmt.Errorf("pool-audit driver: update args=%d", len(args))
	}
	name, ok1 := args[0].(string)
	cluster, ok2 := args[1].(string)
	gpu, ok3 := args[2].(string)
	capacity, ok4 := drvInt(args[3])
	idle, ok5 := drvInt(args[4])
	status, ok6 := args[5].(string)
	id, ok7 := drvInt(args[6])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 || !ok7 {
		return nil, fmt.Errorf("pool-audit driver: bad update arg types %#v", args)
	}
	poolAuditMu.Lock()
	defer poolAuditMu.Unlock()
	if id != poolAuditDB.id {
		return poolAuditResult{0}, nil
	}
	poolAuditDB.name = name
	poolAuditDB.cluster = cluster
	poolAuditDB.gpu = gpu
	poolAuditDB.capacity = capacity
	poolAuditDB.idle = idle
	poolAuditDB.status = status
	poolAuditDB.updates++
	return poolAuditResult{1}, nil
}

func (s poolAuditStmt) Query(args []driver.Value) (driver.Rows, error) {
	q := strings.Join(strings.Fields(s.query), " ")
	switch {
	case strings.Contains(q, "FROM cluster_gpu"):
		return &poolAuditRows{cols: []string{"cluster_ref", "model", "observed_at"}}, nil
	case strings.Contains(q, "FROM compute_pool") && strings.Contains(q, "WHERE p.id"):
		if len(args) != 1 {
			return nil, fmt.Errorf("pool-audit driver: pool lookup args=%d", len(args))
		}
		id, ok := drvInt(args[0])
		if !ok {
			return nil, fmt.Errorf("pool-audit driver: pool id type %T", args[0])
		}
		poolAuditMu.Lock()
		st := poolAuditDB
		poolAuditMu.Unlock()
		if id != st.id {
			return &poolAuditRows{cols: poolCols()}, nil
		}
		return &poolAuditRows{cols: poolCols(), rows: [][]driver.Value{poolValues(st)}}, nil
	default:
		return nil, fmt.Errorf("pool-audit driver: unexpected query: %s", q)
	}
}

func poolCols() []string {
	return []string{"id", "name", "cluster_ref", "gpu_type", "capacity", "idle_ttl_sec", "status", "created_at", "updated_at", "used"}
}

func poolValues(st poolState) []driver.Value {
	return []driver.Value{st.id, st.name, st.cluster, st.gpu, st.capacity, st.idle, st.status, st.created, st.updated, st.used}
}

func (r poolAuditResult) LastInsertId() (int64, error) { return 0, nil }
func (r poolAuditResult) RowsAffected() (int64, error) { return r.n, nil }

func (r *poolAuditRows) Columns() []string { return r.cols }
func (r *poolAuditRows) Close() error      { return nil }
func (r *poolAuditRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func drvInt(v driver.Value) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int32:
		return int64(n), true
	default:
		return 0, false
	}
}

func TestPoolUpdateAuditsCapacityAndStatus(t *testing.T) {
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	poolAuditMu.Lock()
	poolAuditDB = poolState{
		id: 1, name: "prod-a100", cluster: "c1", gpu: "A100",
		capacity: 8, idle: 0, status: store.PoolActive, used: 2,
		created: now, updated: now,
	}
	poolAuditMu.Unlock()

	db, err := sql.Open("cp-pool-audit", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var mu sync.Mutex
	var rows []store.AuditRow
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "ops"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"compute.pool.write"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "ops", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    &store.Store{DB: db},
	}
	s.auditHook = func(row store.AuditRow) {
		mu.Lock()
		rows = append(rows, row)
		mu.Unlock()
	}
	r := s.Engine()
	cks := loginCookie(t, r, "ops", "secret1")

	poolUpdates := func() int {
		t.Helper()
		poolAuditMu.Lock()
		defer poolAuditMu.Unlock()
		return poolAuditDB.updates
	}
	put := func(body string) *http.Response {
		t.Helper()
		w := doJSON(r, http.MethodPut, "/api/v1/compute/pools/1", body, cks)
		res := w.Result()
		t.Cleanup(func() { _ = res.Body.Close() })
		return res
	}
	audits := func() []store.AuditRow {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		out := append([]store.AuditRow(nil), rows...)
		rows = nil
		return out
	}

	// Whitespace and an empty status normalize to the stored row: no write, no audit.
	res := put(`{"name":" prod-a100 ","cluster_ref":" c1 ","gpu_type":" A100 ","capacity":8,"idle_ttl_sec":0,"status":""}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("no-op status=%d", res.StatusCode)
	}
	if poolUpdates() != 0 {
		t.Fatalf("no-op wrote the pool %d times", poolUpdates())
	}
	if got := audits(); len(got) != 0 {
		t.Fatalf("no-op produced audit: %+v", got)
	}

	res = put(`{"name":"prod-a100","cluster_ref":"c1","gpu_type":"A100","capacity":4,"idle_ttl_sec":0,"status":"active"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("capacity status=%d", res.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["capacity"] != float64(4) || body["status"] != "active" {
		t.Fatalf("capacity response=%v", body)
	}
	got := audits()
	if len(got) != 1 {
		t.Fatalf("capacity audits=%d %+v", len(got), got)
	}
	row := got[0]
	if row.Action != "compute.pool.update" || row.TargetType != "compute_pool" || row.TargetID != "1" || row.Result != "ok" {
		t.Fatalf("capacity row=%+v", row)
	}
	if !strings.Contains(row.BeforeJSON, `"capacity":8`) || !strings.Contains(row.AfterJSON, `"capacity":4`) {
		t.Fatalf("capacity before/after = %s / %s", row.BeforeJSON, row.AfterJSON)
	}
	if !strings.Contains(row.BeforeJSON, `"status":"active"`) || !strings.Contains(row.AfterJSON, `"status":"active"`) {
		t.Fatalf("status should stay active: %s / %s", row.BeforeJSON, row.AfterJSON)
	}

	res = put(`{"name":"prod-a100","cluster_ref":"c1","gpu_type":"A100","capacity":4,"idle_ttl_sec":0,"status":"maintenance"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status change status=%d", res.StatusCode)
	}
	got = audits()
	if len(got) != 1 {
		t.Fatalf("status audits=%d %+v", len(got), got)
	}
	row = got[0]
	if !strings.Contains(row.BeforeJSON, `"status":"active"`) || !strings.Contains(row.AfterJSON, `"status":"maintenance"`) {
		t.Fatalf("status before/after = %s / %s", row.BeforeJSON, row.AfterJSON)
	}
	if !strings.Contains(row.BeforeJSON, `"capacity":4`) || !strings.Contains(row.AfterJSON, `"capacity":4`) {
		t.Fatalf("capacity should stay 4: %s / %s", row.BeforeJSON, row.AfterJSON)
	}

	// Saving the same values again must not add another audit row.
	res = put(`{"name":"prod-a100","cluster_ref":"c1","gpu_type":"A100","capacity":4,"idle_ttl_sec":0,"status":"maintenance"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("repeat status=%d", res.StatusCode)
	}
	if got := audits(); len(got) != 0 {
		t.Fatalf("unchanged save produced audit: %+v", got)
	}
	if poolUpdates() != 2 {
		t.Fatalf("updates=%d, want 2 (capacity and status only)", poolUpdates())
	}
}
