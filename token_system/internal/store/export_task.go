package store

import (
	"context"
	"database/sql"
	"time"
)

// ExportTask is one full-list CSV job (batch 6C). FiltersJSON is the canonical
// filter object. LockKey is the fingerprint while the task is still pending,
// and fingerprint#id once it has finished or failed, so a second submit of the
// same export joins the one already running and a later submit can start fresh.
type ExportTask struct {
	ID            int64
	ActorUserID   int64
	ScopeTenantID int64
	Kind          string
	Fingerprint   string
	FiltersJSON   string
	Status        string
	ErrorCode     string
	ErrorMessage  string
	ObjectKey     string
	RowCount      int
	CreatedAt     time.Time
	StartedAt     sql.NullTime
	FinishedAt    sql.NullTime
}

const exportTaskSelect = `
	SELECT id, actor_user_id, scope_tenant_id, kind, fingerprint, filters_json, status,
	       error_code, error_message, object_key, row_count, created_at, started_at, finished_at
	FROM export_task`

// InsertExportTask inserts a pending task. created is false when a task with
// the same fingerprint is already pending: the existing row is returned and
// nothing new is written. A finished task does not hold the lock, so the same
// filters can be exported again later.
func (s *Store) InsertExportTask(ctx context.Context, task ExportTask) (ExportTask, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if task.FiltersJSON == "" {
		task.FiltersJSON = "{}"
	}
	for attempt := 0; attempt < 2; attempt++ {
		res, err := s.DB.ExecContext(ctx, `
			INSERT INTO export_task
			  (actor_user_id, scope_tenant_id, kind, fingerprint, lock_key, filters_json, status)
			VALUES (?, ?, ?, ?, ?, ?, 'pending')`,
			task.ActorUserID, task.ScopeTenantID, task.Kind, task.Fingerprint, task.Fingerprint, task.FiltersJSON)
		if err == nil {
			id, idErr := res.LastInsertId()
			if idErr != nil {
				return ExportTask{}, false, idErr
			}
			got, getErr := s.GetExportTask(ctx, id)
			return got, true, getErr
		}
		if !isDuplicate(err) {
			return ExportTask{}, false, err
		}
		got, getErr := s.getExportByLock(ctx, task.Fingerprint)
		if getErr == sql.ErrNoRows {
			continue // the other task finished and released the lock
		}
		return got, false, getErr
	}
	return ExportTask{}, false, sql.ErrNoRows
}

func (s *Store) GetExportTask(ctx context.Context, id int64) (ExportTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return scanExportTask(s.DB.QueryRowContext(ctx, exportTaskSelect+` WHERE id = ?`, id))
}

// GetExportTaskForActor returns the task only when this user created it.
func (s *Store) GetExportTaskForActor(ctx context.Context, id, actorUserID int64) (ExportTask, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return scanExportTask(s.DB.QueryRowContext(ctx, exportTaskSelect+` WHERE id = ? AND actor_user_id = ?`, id, actorUserID))
}

func (s *Store) getExportByLock(ctx context.Context, lockKey string) (ExportTask, error) {
	return scanExportTask(s.DB.QueryRowContext(ctx, exportTaskSelect+` WHERE lock_key = ?`, lockKey))
}

// ClaimExportTask moves a pending task to running. ok is false when another
// worker already claimed it.
func (s *Store) ClaimExportTask(ctx context.Context, id int64) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE export_task
		SET status = 'running', started_at = CURRENT_TIMESTAMP(3)
		WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// FinishExportTask records the object and releases the lock so the same
// filters can be submitted again. The object key stays the one key of this task.
func (s *Store) FinishExportTask(ctx context.Context, id int64, objectKey string, rowCount int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE export_task
		SET status = 'succeeded', object_key = ?, row_count = ?,
		    error_code = '', error_message = '', finished_at = CURRENT_TIMESTAMP(3),
		    lock_key = CONCAT(fingerprint, '#', id)
		WHERE id = ? AND status = 'running'`, objectKey, rowCount, id)
	return err
}

// FailExportTask records a failure and releases the lock. No object is stored.
func (s *Store) FailExportTask(ctx context.Context, id int64, code, message string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE export_task
		SET status = 'failed', error_code = ?, error_message = ?,
		    finished_at = CURRENT_TIMESTAMP(3),
		    lock_key = CONCAT(fingerprint, '#', id)
		WHERE id = ? AND status IN ('pending', 'running')`,
		cutRunes(code, 64), cutRunes(message, 512), id)
	return err
}

// ListPendingExportIDs returns the oldest pending tasks, at most limit.
func (s *Store) ListPendingExportIDs(ctx context.Context, limit int) ([]int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if limit < 1 {
		limit = 1
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM export_task WHERE status = 'pending' ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ReclaimStaleExports returns tasks that stayed running (a crashed worker)
// to pending so they can be claimed again. The file, if one was written, is
// overwritten at the same object key.
func (s *Store) ReclaimStaleExports(ctx context.Context, startedBefore time.Time) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE export_task
		SET status = 'pending', started_at = NULL
		WHERE status = 'running' AND started_at IS NOT NULL AND started_at < ?`, startedBefore)
	return err
}

func scanExportTask(row *sql.Row) (ExportTask, error) {
	var task ExportTask
	var filters []byte
	err := row.Scan(
		&task.ID, &task.ActorUserID, &task.ScopeTenantID, &task.Kind, &task.Fingerprint,
		&filters, &task.Status, &task.ErrorCode, &task.ErrorMessage, &task.ObjectKey,
		&task.RowCount, &task.CreatedAt, &task.StartedAt, &task.FinishedAt,
	)
	if err != nil {
		return ExportTask{}, err
	}
	task.FiltersJSON = string(filters)
	return task, nil
}
