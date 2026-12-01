package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	PoolActive      = "active"
	PoolMaintenance = "maintenance"

	InstCreating = "creating"
	InstRunning  = "running"
	InstFailed   = "failed"
	InstReleased = "released"
)

type ComputePool struct {
	ID         int64     `json:"id"`
	Name       string    `json:"name"`
	ClusterRef string    `json:"cluster_ref"`
	GPUType    string    `json:"gpu_type"`
	Capacity   int       `json:"capacity"`
	Used       int       `json:"used"`
	Available  int       `json:"available"`
	IdleTTLSec int       `json:"idle_ttl_sec"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type ComputeInstance struct {
	InstanceID string `json:"instance_id"`
	PoolID     int64  `json:"pool_id"`
	PoolName   string `json:"pool_name,omitempty"`
	GPUType    string `json:"gpu_type,omitempty"`
	Model      string `json:"model"`
	Status     string `json:"status"`
	GPUCount   int    `json:"gpu_count"`
	// NodeName is the node the cards were placed on (node-level allocation,
	// GPU_ALLOCATION=node). Empty for instances placed at pool level.
	NodeName     string     `json:"node_name,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	ReleasedAt   *time.Time `json:"released_at,omitempty"`
	LastActiveAt *time.Time `json:"last_active_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type ComputeInstanceQuery struct {
	PoolID int64
	Model  string
	Status string
}

// SeedCompute removes the old empty-database sample pool. It used to insert
// local-gpu / sim-A100 when the table was empty; that row is not a real pool.
// Instances on it go first because of fk_compute_instance_pool. A pool the
// operator renamed or retyped is left alone.
func (s *Store) SeedCompute() error {
	_, err := s.DB.Exec(`
		DELETE i FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id
		WHERE p.name = 'local-gpu' AND p.cluster_ref = 'local' AND p.gpu_type = 'sim-A100'`)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`
		DELETE FROM compute_pool
		WHERE name = 'local-gpu' AND cluster_ref = 'local' AND gpu_type = 'sim-A100'`)
	return err
}

func (s *Store) ListComputePools() ([]ComputePool, error) {
	rows, err := s.DB.Query(`
		SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, IFNULL(p.idle_ttl_sec, 0), p.status, p.created_at, p.updated_at,
		       IFNULL((
		         SELECT SUM(i.gpu_count) FROM compute_instance i
		         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
		       ), 0)
		FROM compute_pool p
		ORDER BY p.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ComputePool, 0)
	for rows.Next() {
		p, err := scanPool(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetComputePool(id int64) (ComputePool, error) {
	row := s.DB.QueryRow(`
		SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, IFNULL(p.idle_ttl_sec, 0), p.status, p.created_at, p.updated_at,
		       IFNULL((
		         SELECT SUM(i.gpu_count) FROM compute_instance i
		         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
		       ), 0)
		FROM compute_pool p
		WHERE p.id = ?`, id)
	return scanPool(row)
}

func (s *Store) CreateComputePool(p ComputePool) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO compute_pool (name, cluster_ref, gpu_type, capacity, idle_ttl_sec, status)
		VALUES (?, ?, ?, ?, ?, ?)`,
		p.Name, p.ClusterRef, p.GPUType, p.Capacity, p.IdleTTLSec, p.Status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateComputePool(p ComputePool) error {
	res, err := s.DB.Exec(`
		UPDATE compute_pool
		SET name = ?, cluster_ref = ?, gpu_type = ?, capacity = ?, idle_ttl_sec = ?, status = ?
		WHERE id = ?`,
		p.Name, p.ClusterRef, p.GPUType, p.Capacity, p.IdleTTLSec, p.Status, p.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) UsedGPUs(poolID int64) (int, error) {
	var n sql.NullInt64
	err := s.DB.QueryRow(`
		SELECT SUM(gpu_count) FROM compute_instance
		WHERE pool_id = ? AND status IN ('creating', 'running')`, poolID).Scan(&n)
	if err != nil {
		return 0, err
	}
	if !n.Valid {
		return 0, nil
	}
	return int(n.Int64), nil
}

func (s *Store) ListComputeInstances(q ComputeInstanceQuery) ([]ComputeInstance, error) {
	parts := make([]string, 0, 3)
	args := make([]any, 0, 3)
	if q.PoolID > 0 {
		parts = append(parts, "i.pool_id = ?")
		args = append(args, q.PoolID)
	}
	if m := strings.TrimSpace(q.Model); m != "" {
		parts = append(parts, "i.model = ?")
		args = append(args, m)
	}
	if st := strings.TrimSpace(q.Status); st != "" {
		parts = append(parts, "i.status = ?")
		args = append(args, st)
	}
	where := ""
	if len(parts) > 0 {
		where = " WHERE " + strings.Join(parts, " AND ")
	}
	rows, err := s.DB.Query(`
		SELECT i.instance_id, i.pool_id, p.name, p.gpu_type, i.model, i.status, i.gpu_count, i.node_name,
		       i.started_at, i.released_at, i.last_active_at, i.created_at, i.updated_at
		FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id`+where+`
		ORDER BY i.created_at DESC, i.instance_id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ComputeInstance, 0)
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetComputeInstance(id string) (ComputeInstance, error) {
	row := s.DB.QueryRow(`
		SELECT i.instance_id, i.pool_id, p.name, p.gpu_type, i.model, i.status, i.gpu_count, i.node_name,
		       i.started_at, i.released_at, i.last_active_at, i.created_at, i.updated_at
		FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id
		WHERE i.instance_id = ?`, id)
	return scanInstance(row)
}

func (s *Store) FindRunningInstance(poolID int64, model string) (ComputeInstance, error) {
	row := s.DB.QueryRow(`
		SELECT i.instance_id, i.pool_id, p.name, p.gpu_type, i.model, i.status, i.gpu_count, i.node_name,
		       i.started_at, i.released_at, i.last_active_at, i.created_at, i.updated_at
		FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id
		WHERE i.pool_id = ? AND i.model = ? AND i.status = 'running'
		ORDER BY i.started_at ASC, i.instance_id ASC
		LIMIT 1`, poolID, model)
	return scanInstance(row)
}

func (s *Store) FindRunningByModel(model string) (ComputeInstance, error) {
	row := s.DB.QueryRow(`
		SELECT i.instance_id, i.pool_id, p.name, p.gpu_type, i.model, i.status, i.gpu_count, i.node_name,
		       i.started_at, i.released_at, i.last_active_at, i.created_at, i.updated_at
		FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id
		WHERE i.model = ? AND i.status = 'running'
		ORDER BY i.started_at ASC, i.instance_id ASC
		LIMIT 1`, model)
	return scanInstance(row)
}

func (s *Store) InsertComputeInstance(in ComputeInstance) error {
	_, err := s.DB.Exec(`
		INSERT INTO compute_instance (instance_id, pool_id, model, status, gpu_count, node_name, started_at, released_at, last_active_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.InstanceID, in.PoolID, in.Model, in.Status, in.GPUCount, in.NodeName,
		nullTime(in.StartedAt), nullTime(in.ReleasedAt), nullTime(in.LastActiveAt))
	return err
}

func (s *Store) SetComputeInstanceStatus(id, status string, started, released *time.Time) error {
	res, err := s.DB.Exec(`
		UPDATE compute_instance
		SET status = ?, started_at = COALESCE(?, started_at), released_at = COALESCE(?, released_at)
		WHERE instance_id = ?`,
		status, nullTime(started), nullTime(released), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) TouchComputeLastActive(id string, at time.Time) error {
	res, err := s.DB.Exec(`
		UPDATE compute_instance SET last_active_at = ? WHERE instance_id = ?`, at.UTC(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) HasActiveResourceInstance(ctx context.Context, instanceID string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM resource_instance
		WHERE instance_id = ? AND status <> 'RELEASED'`, instanceID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) FirstActivePool(gpuType string) (ComputePool, error) {
	gpuType = strings.TrimSpace(gpuType)
	if gpuType != "" {
		row := s.DB.QueryRow(`
			SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, IFNULL(p.idle_ttl_sec, 0), p.status, p.created_at, p.updated_at,
			       IFNULL((
			         SELECT SUM(i.gpu_count) FROM compute_instance i
			         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
			       ), 0)
			FROM compute_pool p
			WHERE p.status = 'active' AND p.gpu_type = ?
			ORDER BY p.id ASC LIMIT 1`, gpuType)
		p, err := scanPool(row)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return ComputePool{}, err
		}
	}
	row := s.DB.QueryRow(`
		SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, IFNULL(p.idle_ttl_sec, 0), p.status, p.created_at, p.updated_at,
		       IFNULL((
		         SELECT SUM(i.gpu_count) FROM compute_instance i
		         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
		       ), 0)
		FROM compute_pool p
		WHERE p.status = 'active'
		ORDER BY p.id ASC LIMIT 1`)
	return scanPool(row)
}

func scanPool(sc scanner) (ComputePool, error) {
	var p ComputePool
	err := sc.Scan(&p.ID, &p.Name, &p.ClusterRef, &p.GPUType, &p.Capacity, &p.IdleTTLSec, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.Used)
	if err != nil {
		return ComputePool{}, err
	}
	p.Available = p.Capacity - p.Used
	if p.Available < 0 {
		p.Available = 0
	}
	return p, nil
}

func scanInstance(sc scanner) (ComputeInstance, error) {
	var in ComputeInstance
	var started, released, lastActive sql.NullTime
	err := sc.Scan(
		&in.InstanceID, &in.PoolID, &in.PoolName, &in.GPUType, &in.Model, &in.Status, &in.GPUCount, &in.NodeName,
		&started, &released, &lastActive, &in.CreatedAt, &in.UpdatedAt,
	)
	if err != nil {
		return ComputeInstance{}, err
	}
	if started.Valid {
		t := started.Time
		in.StartedAt = &t
	}
	if released.Valid {
		t := released.Time
		in.ReleasedAt = &t
	}
	if lastActive.Valid {
		t := lastActive.Time
		in.LastActiveAt = &t
	}
	return in, nil
}

func NormalizePoolStatus(s string) string {
	if strings.TrimSpace(s) == PoolMaintenance {
		return PoolMaintenance
	}
	return PoolActive
}

func ValidInstanceStatus(s string) bool {
	switch s {
	case InstCreating, InstRunning, InstFailed, InstReleased:
		return true
	default:
		return false
	}
}

func OccupyingGPUs(status string) bool {
	return status == InstCreating || status == InstRunning
}

func (s *Store) ResourceTenant(ctx context.Context, instanceID string) (int64, string, bool) {
	var tenantID int64
	var sku string
	err := s.DB.QueryRowContext(ctx, `
		SELECT tenant_id, sku_code FROM resource_instance WHERE instance_id = ?`, instanceID).Scan(&tenantID, &sku)
	if err != nil {
		return 0, "", false
	}
	return tenantID, sku, true
}

func ErrPoolCapacity(used, need, cap int) error {
	return fmt.Errorf("pool capacity exceeded: used=%d need=%d capacity=%d", used, need, cap)
}
