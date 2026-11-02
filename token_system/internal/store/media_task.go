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
