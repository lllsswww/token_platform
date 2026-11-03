package store

import (
	"database/sql"
	"time"
)

type MediaTask struct {
	ID             string
	RequestID      string
	TenantID       int64
	TokenID        int64
	PublicModel    string
	ChannelID      int64
	UpstreamTaskID string
	Kind           string
	Status         string
	Prompt         string
	ResultJSON     string
	ErrorCode      string
	ErrorMessage   string
	BillQuantity   string
	BillUnit       string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	FinishedAt     *time.Time
	ExpiresAt      *time.Time
}

func (s *Store) InsertMediaTask(t MediaTask) error {
	_, err := s.DB.Exec(`
		INSERT INTO media_task (
			id, request_id, tenant_id, token_id, public_model, channel_id, upstream_task_id,
			kind, status, prompt, result_json, error_code, error_message, bill_quantity, bill_unit, finished_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.RequestID, t.TenantID, t.TokenID, t.PublicModel, t.ChannelID, nullString(t.UpstreamTaskID),
		t.Kind, t.Status, t.Prompt, nullString(t.ResultJSON), nullString(t.ErrorCode), nullString(t.ErrorMessage),
		t.BillQuantity, nullString(t.BillUnit), t.FinishedAt, t.ExpiresAt)
	return err
}

func (s *Store) GetMediaTask(id string) (MediaTask, error) {
	row := s.DB.QueryRow(`
		SELECT id, request_id, tenant_id, token_id, public_model, channel_id, IFNULL(upstream_task_id, ''),
		       kind, status, prompt, IFNULL(result_json, ''), IFNULL(error_code, ''), IFNULL(error_message, ''),
		       bill_quantity, IFNULL(bill_unit, ''), created_at, updated_at, finished_at, expires_at
		FROM media_task WHERE id = ?`, id)
	return scanMediaTask(row)
}

// ImageFile is one archived studio image. Bytes and upstream URLs stay out of this JSON.
type ImageFile struct {
	Index       int    `json:"index"`
	Key         string `json:"key"`
	ContentType string `json:"content_type"`
}

// ImageResult is the media_task.result_json written for a finished image generation.
type ImageResult struct {
	Size           string      `json:"size"`
	N              int         `json:"n"`
	ReferenceCount int         `json:"reference_count"`
	Files          []ImageFile `json:"files"`
}

// ListImageTasks returns done image tasks for one tenant, newest first.
// limit defaults to 30 and is capped at 100.
// A cursor is created_at plus id: rows strictly before that pair.
func (s *Store) ListImageTasks(tenantID int64, limit int, before time.Time, beforeID string) ([]MediaTask, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	q := `
		SELECT id, request_id, tenant_id, token_id, public_model, channel_id, IFNULL(upstream_task_id, ''),
		       kind, status, prompt, IFNULL(result_json, ''), IFNULL(error_code, ''), IFNULL(error_message, ''),
		       bill_quantity, IFNULL(bill_unit, ''), created_at, updated_at, finished_at, expires_at
		FROM media_task
		WHERE tenant_id = ? AND kind = 'image' AND status = 'done'`
	args := []any{tenantID}
	if !before.IsZero() && beforeID != "" {
		q += ` AND (created_at < ? OR (created_at = ? AND id < ?))`
		args = append(args, before, before, beforeID)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MediaTask, 0, limit)
	for rows.Next() {
		task, err := scanMediaTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, task)
	}
	return out, rows.Err()
}

// CountPendingReferences counts reference uploads the tenant has not consumed or deleted.
func (s *Store) CountPendingReferences(tenantID int64) (int, error) {
	var n int
	err := s.DB.QueryRow(
		`SELECT COUNT(*) FROM media_task WHERE tenant_id = ? AND kind = 'reference' AND status = 'pending'`,
		tenantID,
	).Scan(&n)
	return n, err
}

func (s *Store) UpdateMediaTask(t MediaTask) error {
	_, err := s.DB.Exec(`
		UPDATE media_task
		SET upstream_task_id = ?, status = ?, result_json = ?, error_code = ?, error_message = ?,
		    bill_quantity = ?, bill_unit = ?, finished_at = ?
		WHERE id = ?`,
		nullString(t.UpstreamTaskID), t.Status, nullString(t.ResultJSON), nullString(t.ErrorCode), nullString(t.ErrorMessage),
		t.BillQuantity, nullString(t.BillUnit), t.FinishedAt, t.ID)
	return err
}

func scanMediaTask(sc scanner) (MediaTask, error) {
	var t MediaTask
	var finished, expires sql.NullTime
	err := sc.Scan(
		&t.ID, &t.RequestID, &t.TenantID, &t.TokenID, &t.PublicModel, &t.ChannelID, &t.UpstreamTaskID,
		&t.Kind, &t.Status, &t.Prompt, &t.ResultJSON, &t.ErrorCode, &t.ErrorMessage,
		&t.BillQuantity, &t.BillUnit, &t.CreatedAt, &t.UpdatedAt, &finished, &expires,
	)
	if err != nil {
		return MediaTask{}, err
	}
	if finished.Valid {
		t.FinishedAt = &finished.Time
	}
	if expires.Valid {
		t.ExpiresAt = &expires.Time
	}
	return t, nil
}
