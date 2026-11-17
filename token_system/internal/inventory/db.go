package inventory

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// DB persists collector reports and reservation holds in MySQL.
type DB struct {
	SQL          *sql.DB
	WatermarkPct int
	MaxAge       time.Duration
	Now          func() time.Time
	// NodeGPU turns on node-level GPU accounting (GPU_ALLOCATION=node): the
	// summary subtracts the platform's own instances from each node's idle
	// cards. Off, the GPU part of the summary is exactly the reported idle count.
	NodeGPU bool
}

func (d *DB) now() time.Time {
	if d != nil && d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *DB) pct() int {
	if d == nil || d.WatermarkPct == 0 {
		return DefaultWatermarkPct
	}
	if d.WatermarkPct < 0 {
		return 0
	}
	return d.WatermarkPct
}

func (d *DB) maxAge() time.Duration {
	if d == nil || d.MaxAge == 0 {
		return DefaultMaxAge
	}
	if d.MaxAge < 0 {
		return 0
	}
	return d.MaxAge
}

func (d *DB) Apply(ctx context.Context, report Report) error {
	if d == nil || d.SQL == nil {
		return fmt.Errorf("inventory db is not configured")
	}
	report.ClusterRef = strings.TrimSpace(report.ClusterRef)
	if report.ClusterRef == "" {
		return ErrEmptyCluster
	}
	if report.ObservedAt.IsZero() {
		report.ObservedAt = d.now()
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if report.Storage != nil {
		if err := d.upsertStorage(ctx, tx, report); err != nil {
			return err
		}
	}
	if report.Network != nil {
		if err := d.upsertNetwork(ctx, tx, report); err != nil {
			return err
		}
	}
	if report.GPUs != nil {
		if err := d.upsertGPU(ctx, tx, report); err != nil {
			return err
		}
	}
	if err := d.reconcilePools(ctx, tx, report.ClusterRef, report.GPUs != nil); err != nil {
		return err
	}
	return tx.Commit()
}

// withAccounting appends the accounting columns an upsert should write.
func withAccounting(cols, marks, update string, args []any, mode string, ratio float64) (string, string, string, []any) {
	if mode != "" {
		cols += ", accounting"
		marks += ", ?"
		update += ", accounting = VALUES(accounting)"
		args = append(args, mode)
	}
	if ratio > 0 {
		cols += ", overcommit_ratio"
		marks += ", ?"
		update += ", overcommit_ratio = VALUES(overcommit_ratio)"
		args = append(args, ratio)
	}
	return cols, marks, update, args
}

func (d *DB) upsertStorage(ctx context.Context, tx *sql.Tx, report Report) error {
	for _, row := range report.Storage {
		at := row.ObservedAt
		if at.IsZero() {
			at = report.ObservedAt
		}
		enc, reach := 0, 0
		if row.Encrypted {
			enc = 1
		}
		if row.Reachable {
			reach = 1
		}
		if row.Replication <= 0 {
			row.Replication = 1
		}
		row.StorageClass = strings.TrimSpace(row.StorageClass)
		row.Protocol = strings.TrimSpace(row.Protocol)
		row.Fabric = strings.TrimSpace(row.Fabric)
		row.NetworkID = strings.TrimSpace(row.NetworkID)
		mode, err := ValidateAccounting(row.Accounting, row.OvercommitRatio)
		if err != nil {
			return err
		}
		// accounting / overcommit_ratio are written only when the report names
		// them: a collector pass that does not know about them must never flip a
		// target an operator switched to quota back to observed.
		cols := `cluster_ref, storage_class, protocol, fabric, network_id, endpoint,
				capacity_total_gb, capacity_free_gb, throughput_mbps, replication, encrypted, reachable, observed_at`
		marks := `?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?`
		update := `fabric = VALUES(fabric), network_id = VALUES(network_id), endpoint = VALUES(endpoint),
				capacity_total_gb = VALUES(capacity_total_gb), capacity_free_gb = VALUES(capacity_free_gb),
				throughput_mbps = VALUES(throughput_mbps), replication = VALUES(replication),
				encrypted = VALUES(encrypted), reachable = VALUES(reachable), observed_at = VALUES(observed_at)`
		args := []any{report.ClusterRef, row.StorageClass, row.Protocol, row.Fabric, row.NetworkID, row.Endpoint,
			row.CapacityTotalGB, row.CapacityFreeGB, row.ThroughputMbps, row.Replication, enc, reach, at}
		cols, marks, update, args = withAccounting(cols, marks, update, args, mode, row.OvercommitRatio)
		if _, err := tx.ExecContext(ctx, `INSERT INTO cluster_storage (`+cols+`) VALUES (`+marks+`)
			ON DUPLICATE KEY UPDATE `+update, args...); err != nil {
			return err
		}
	}
	args := []any{report.ClusterRef}
	q := `UPDATE cluster_storage SET reachable = 0 WHERE cluster_ref = ?`
	if len(report.Storage) > 0 {
		parts := make([]string, 0, len(report.Storage))
		for _, row := range report.Storage {
			parts = append(parts, "(?,?)")
			args = append(args, strings.TrimSpace(row.StorageClass), strings.TrimSpace(row.Protocol))
		}
		q += ` AND (storage_class, protocol) NOT IN (` + strings.Join(parts, ",") + `)`
	}
	_, err := tx.ExecContext(ctx, q, args...)
	return err
}

func (d *DB) upsertNetwork(ctx context.Context, tx *sql.Tx, report Report) error {
	for _, row := range report.Network {
		at := row.ObservedAt
		if at.IsZero() {
			at = report.ObservedAt
		}
		healthy := 0
		if row.Healthy {
			healthy = 1
		}
		row.Fabric = strings.TrimSpace(row.Fabric)
		row.NetworkID = strings.TrimSpace(row.NetworkID)
		mode, err := ValidateAccounting(row.Accounting, row.OvercommitRatio)
		if err != nil {
			return err
		}
		cols := `cluster_ref, fabric, network_id, bandwidth_mbps, healthy, observed_at`
		marks := `?, ?, ?, ?, ?, ?`
		update := `bandwidth_mbps = VALUES(bandwidth_mbps), healthy = VALUES(healthy), observed_at = VALUES(observed_at)`
		args := []any{report.ClusterRef, row.Fabric, row.NetworkID, row.BandwidthMbps, healthy, at}
		cols, marks, update, args = withAccounting(cols, marks, update, args, mode, row.OvercommitRatio)
		if _, err := tx.ExecContext(ctx, `INSERT INTO cluster_network (`+cols+`) VALUES (`+marks+`)
			ON DUPLICATE KEY UPDATE `+update, args...); err != nil {
			return err
		}
	}
	args := []any{report.ClusterRef}
	q := `UPDATE cluster_network SET healthy = 0 WHERE cluster_ref = ?`
	if len(report.Network) > 0 {
		parts := make([]string, 0, len(report.Network))
		for _, row := range report.Network {
			parts = append(parts, "(?,?)")
			args = append(args, strings.TrimSpace(row.Fabric), strings.TrimSpace(row.NetworkID))
		}
		q += ` AND (fabric, network_id) NOT IN (` + strings.Join(parts, ",") + `)`
	}
	_, err := tx.ExecContext(ctx, q, args...)
	return err
}

func (d *DB) upsertGPU(ctx context.Context, tx *sql.Tx, report Report) error {
	for _, row := range report.GPUs {
		at := row.ObservedAt
		if at.IsZero() {
			at = report.ObservedAt
		}
		uuid := strings.TrimSpace(row.UUID)
		if uuid == "" {
			return ErrEmptyDeviceUUID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cluster_gpu (cluster_ref, node_name, device_uuid, model, memory_gb, status, mig_profile, observed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
				node_name = VALUES(node_name), model = VALUES(model), memory_gb = VALUES(memory_gb),
				status = VALUES(status), mig_profile = VALUES(mig_profile), observed_at = VALUES(observed_at)`,
			report.ClusterRef, row.NodeName, uuid, strings.TrimSpace(row.Model), row.MemoryGB, NormalizeGPUStatus(row.Status), row.MIGProfile, at); err != nil {
			return err
		}
	}
	args := []any{GPUUnhealthy, report.ClusterRef}
	q := `UPDATE cluster_gpu SET status = ? WHERE cluster_ref = ?`
	if len(report.GPUs) > 0 {
		parts := make([]string, 0, len(report.GPUs))
		for _, row := range report.GPUs {
			parts = append(parts, "?")
			args = append(args, strings.TrimSpace(row.UUID))
		}
		q += ` AND device_uuid NOT IN (` + strings.Join(parts, ",") + `)`
	}
	_, err := tx.ExecContext(ctx, q, args...)
	return err
}

func (d *DB) reconcilePools(ctx context.Context, tx *sql.Tx, cluster string, fromDevices bool) error {
	cutoff := d.now().Add(-d.maxAge())
	if fromDevices {
		if _, err := tx.ExecContext(ctx, `
		UPDATE compute_pool p
		JOIN (
			SELECT LOWER(model) model, COUNT(*) cnt
			FROM cluster_gpu
			WHERE cluster_ref = ? AND status IN (?, ?) AND observed_at >= ?
			GROUP BY LOWER(model)
		) g ON p.cluster_ref = ? AND LOWER(p.gpu_type) = g.model
		SET p.capacity = g.cnt, p.status = 'active'`,
			cluster, GPUIdle, GPUAllocated, cutoff, cluster); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE compute_pool p
		SET p.status = 'maintenance'
		WHERE p.cluster_ref = ?
		  AND EXISTS (
			SELECT 1 FROM cluster_gpu g WHERE g.cluster_ref = p.cluster_ref AND LOWER(g.model) = LOWER(p.gpu_type)
		  )
		  AND NOT EXISTS (
			SELECT 1 FROM cluster_gpu g
			WHERE g.cluster_ref = p.cluster_ref AND LOWER(g.model) = LOWER(p.gpu_type)
			  AND g.status IN (?, ?) AND g.observed_at >= ?
		  )`, cluster, GPUIdle, GPUAllocated, cutoff)
	return err
}

func (d *DB) ReserveStorage(ctx context.Context, q Query) (StorageTarget, error) {
	return d.reserveStorage(ctx, q)
}

func (d *DB) reserveStorage(ctx context.Context, q Query) (StorageTarget, error) {
	if d == nil || d.SQL == nil {
		return StorageTarget{}, fmt.Errorf("inventory db is not configured")
	}
	q = d.fill(q)
	if err := requireHolder(q.Holder); err != nil {
		return StorageTarget{}, err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return StorageTarget{}, err
	}
	defer func() { _ = tx.Rollback() }()
	targets, err := d.loadStorage(ctx, tx, q.ClusterRef, true)
	if err != nil {
		return StorageTarget{}, err
	}
	networks, err := d.loadNetwork(ctx, tx, q.ClusterRef, true)
	if err != nil {
		return StorageTarget{}, err
	}
	holds, err := d.loadHolds(ctx, tx, KindStorage)
	if err != nil {
		return StorageTarget{}, err
	}
	target, err := ChooseStorage(targets, networks, holds, q)
	if err != nil {
		return StorageTarget{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO inventory_hold (holder, kind, target_id, amount) VALUES (?, ?, ?, ?)`,
		q.Holder, KindStorage, target.ID, q.Need); err != nil {
		return StorageTarget{}, err
	}
	if err := tx.Commit(); err != nil {
		return StorageTarget{}, err
	}
	return target, nil
}

func (d *DB) ReserveNetwork(ctx context.Context, q Query) (NetworkTarget, error) {
	if d == nil || d.SQL == nil {
		return NetworkTarget{}, fmt.Errorf("inventory db is not configured")
	}
	q = d.fill(q)
	if err := requireHolder(q.Holder); err != nil {
		return NetworkTarget{}, err
	}
	tx, err := d.SQL.BeginTx(ctx, nil)
	if err != nil {
		return NetworkTarget{}, err
	}
	defer func() { _ = tx.Rollback() }()
	targets, err := d.loadNetwork(ctx, tx, q.ClusterRef, true)
	if err != nil {
		return NetworkTarget{}, err
	}
	holds, err := d.loadHolds(ctx, tx, KindNetwork)
	if err != nil {
		return NetworkTarget{}, err
	}
	target, err := ChooseNetwork(targets, holds, q)
	if err != nil {
		return NetworkTarget{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO inventory_hold (holder, kind, target_id, amount) VALUES (?, ?, ?, ?)`,
		q.Holder, KindNetwork, target.ID, q.Need); err != nil {
		return NetworkTarget{}, err
	}
	if err := tx.Commit(); err != nil {
		return NetworkTarget{}, err
	}
	return target, nil
}

func (d *DB) fill(q Query) Query {
	if q.Now.IsZero() {
		q.Now = d.now()
	}
	if q.MaxAge == 0 {
		q.MaxAge = d.maxAge()
	}
	if q.WatermarkPct == 0 {
		q.WatermarkPct = d.pct()
	}
	if q.Need <= 0 {
		q.Need = 1
	}
	q.Holder = strings.TrimSpace(q.Holder)
	q.ClusterRef = strings.TrimSpace(q.ClusterRef)
	q.StorageClass = strings.TrimSpace(q.StorageClass)
	q.Fabric = strings.TrimSpace(q.Fabric)
	q.NetworkID = strings.TrimSpace(q.NetworkID)
	q.Protocol = strings.TrimSpace(q.Protocol)
	return q
}

func requireHolder(holder string) error {
	if strings.TrimSpace(holder) == "" {
		return fmt.Errorf("%w: holder", ErrEmptyCluster)
	}
	return nil
}

func (d *DB) Release(ctx context.Context, holder string) error {
	if d == nil || d.SQL == nil {
		return fmt.Errorf("inventory db is not configured")
	}
	holder = strings.TrimSpace(holder)
	if holder == "" {
		return nil
	}
	_, err := d.SQL.ExecContext(ctx, `DELETE FROM inventory_hold WHERE holder = ?`, holder)
	return err
}

func (d *DB) Snapshot(ctx context.Context) (Snapshot, error) {
	if d == nil || d.SQL == nil {
		return Snapshot{}, fmt.Errorf("inventory db is not configured")
	}
	storage, err := d.loadStorage(ctx, d.SQL, "", false)
	if err != nil {
		return Snapshot{}, err
	}
	network, err := d.loadNetwork(ctx, d.SQL, "", false)
	if err != nil {
		return Snapshot{}, err
	}
	gpus, err := d.loadGPU(ctx, d.SQL)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Storage: storage, Network: network, GPUs: gpus}, nil
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (d *DB) loadStorage(ctx context.Context, q queryer, cluster string, lock bool) ([]StorageTarget, error) {
	sqlText := `
		SELECT id, cluster_ref, storage_class, protocol, fabric, network_id, endpoint,
		       capacity_total_gb, capacity_free_gb, throughput_mbps, replication, encrypted, reachable, observed_at,
		       accounting, overcommit_ratio
		FROM cluster_storage`
	var args []any
	if cluster != "" {
		sqlText += ` WHERE cluster_ref = ?`
		args = append(args, cluster)
	}
	if lock {
		sqlText += ` FOR UPDATE`
	}
	rows, err := q.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StorageTarget
	for rows.Next() {
		var t StorageTarget
		var enc, reach int
		if err := rows.Scan(&t.ID, &t.ClusterRef, &t.StorageClass, &t.Protocol, &t.Fabric, &t.NetworkID, &t.Endpoint,
			&t.CapacityTotalGB, &t.CapacityFreeGB, &t.ThroughputMbps, &t.Replication, &enc, &reach, &t.ObservedAt,
			&t.Accounting, &t.OvercommitRatio); err != nil {
			return nil, err
		}
		t.Encrypted = enc == 1
		t.Reachable = reach == 1
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) loadNetwork(ctx context.Context, q queryer, cluster string, lock bool) ([]NetworkTarget, error) {
	sqlText := `SELECT id, cluster_ref, fabric, network_id, bandwidth_mbps, healthy, observed_at, accounting, overcommit_ratio FROM cluster_network`
	var args []any
	if cluster != "" {
		sqlText += ` WHERE cluster_ref = ?`
		args = append(args, cluster)
	}
	if lock {
		sqlText += ` FOR UPDATE`
	}
	rows, err := q.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NetworkTarget
	for rows.Next() {
		var t NetworkTarget
		var healthy int
		if err := rows.Scan(&t.ID, &t.ClusterRef, &t.Fabric, &t.NetworkID, &t.BandwidthMbps, &healthy, &t.ObservedAt,
			&t.Accounting, &t.OvercommitRatio); err != nil {
			return nil, err
		}
		t.Healthy = healthy == 1
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) loadGPU(ctx context.Context, q queryer) ([]GPUDevice, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, cluster_ref, node_name, device_uuid, model, memory_gb, status, mig_profile, observed_at FROM cluster_gpu`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GPUDevice
	for rows.Next() {
		var t GPUDevice
		if err := rows.Scan(&t.ID, &t.ClusterRef, &t.NodeName, &t.UUID, &t.Model, &t.MemoryGB, &t.Status, &t.MIGProfile, &t.ObservedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) loadHolds(ctx context.Context, q queryer, kind string) ([]Hold, error) {
	rows, err := q.QueryContext(ctx, `SELECT holder, kind, target_id, amount FROM inventory_hold WHERE kind = ?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Hold
	for rows.Next() {
		var h Hold
		if err := rows.Scan(&h.Holder, &h.Kind, &h.TargetID, &h.Amount); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
