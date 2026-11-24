package catalog

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"token_system/internal/redact"
)

// stepUndo is one resource's rollback, tied to the step row that created it
// so the compensation result can be written back onto that row.
type stepUndo struct {
	id   int64
	undo func() error
}

// openStep inserts a running provisioning_step. Batch 5B moves the Saga onto
// the task queue; it must keep calling this (and closeStep / noteCompensation)
// or the console step list stops at the last synchronous run.
func (s *Service) openStep(ctx context.Context, job Job, kind, resourceType, skuCode, name string) (int64, error) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return 0, fmt.Errorf("provision step: store is not configured")
	}
	return s.Store.InsertStep(ctx, Step{
		ProvisioningID: job.ProvisioningID,
		Attempt:        job.RetryCount,
		Kind:           kind,
		ResourceType:   strings.TrimSpace(resourceType),
		SKUCode:        clipRunes(strings.TrimSpace(skuCode), 64),
		Name:           clipRunes(stepLabel(name, resourceType), 128),
		Status:         StepRunning,
		StartedAt:      s.now(),
	})
}

func (s *Service) closeStep(ctx context.Context, id int64, status string, cause error) error {
	if id == 0 || s == nil || s.Store == nil {
		return nil
	}
	return s.Store.FinishStep(ctx, id, status, stepErrText(cause), s.now())
}

// abortStep marks the step failed and returns cause, joined with a write
// error so a lost row is not silent.
func (s *Service) abortStep(ctx context.Context, id int64, cause error) error {
	if cerr := s.closeStep(ctx, id, StepFailed, cause); cerr != nil {
		return fmt.Errorf("%w; 步骤记录失败: %v", cause, cerr)
	}
	return cause
}

func (s *Service) noteCompensation(ctx context.Context, id int64, undoErr error) {
	if s == nil || s.Store == nil || id == 0 {
		return
	}
	status := StepCompensateOK
	msg := ""
	if undoErr != nil {
		status = StepCompensateFailed
		msg = stepErrText(undoErr)
	}
	if err := s.Store.SetStepCompensation(ctx, id, status, msg); err != nil {
		log.Printf("provision step compensate %d: %v", id, err)
	}
}

func applyStepUndos(ctx context.Context, s *Service, undos []stepUndo) error {
	fns := make([]func() error, len(undos))
	for i, u := range undos {
		u := u
		fns[i] = func() error {
			var err error
			if u.undo != nil {
				err = u.undo()
			}
			if u.id != 0 {
				s.noteCompensation(ctx, u.id, err)
			}
			return err
		}
	}
	return applyUndos(fns)
}

func stepLabel(name, resourceType string) string {
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return strings.TrimSpace(resourceType)
}

func stepErrText(err error) string {
	if err == nil {
		return ""
	}
	// Same budget as rollback_reason: the public part is first, so a cut
	// drops cluster detail before it drops the sentence a tenant can read.
	return redact.Truncate(err.Error(), 400)
}

func clipRunes(s string, n int) string {
	return redact.Truncate(s, n)
}

func (s *Store) InsertStep(ctx context.Context, in Step) (int64, error) {
	seq, err := s.nextStepSeq(ctx, in.ProvisioningID)
	if err != nil {
		return 0, err
	}
	started := in.StartedAt
	if started.IsZero() {
		started = time.Now()
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO provisioning_step (
			provisioning_id, seq, attempt, kind, resource_type, sku_code, name, status, started_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.ProvisioningID, seq, in.Attempt, in.Kind, in.ResourceType, in.SKUCode, in.Name, in.Status, started)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) nextStepSeq(ctx context.Context, provisioningID string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT IFNULL(MAX(seq), 0) + 1 FROM provisioning_step WHERE provisioning_id = ?`, provisioningID).Scan(&n)
	return n, err
}

func (s *Store) FinishStep(ctx context.Context, id int64, status, errMsg string, finished time.Time) error {
	if id == 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE provisioning_step
		SET status = ?, error_message = ?, finished_at = ?
		WHERE id = ?`, status, errMsg, finished, id)
	return err
}

func (s *Store) SetStepCompensation(ctx context.Context, id int64, status, errMsg string) error {
	if id == 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE provisioning_step
		SET compensate_status = ?, compensate_error = ?
		WHERE id = ?`, status, errMsg, id)
	return err
}

func (s *Store) ListSteps(ctx context.Context, provisioningID string) ([]Step, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, provisioning_id, seq, attempt, kind, resource_type, sku_code, name, status,
		       error_message, compensate_status, compensate_error, started_at, finished_at
		FROM provisioning_step
		WHERE provisioning_id = ?
		ORDER BY seq ASC, id ASC`, provisioningID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Step, 0)
	for rows.Next() {
		st, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func scanStep(row interface{ Scan(dest ...any) error }) (Step, error) {
	var st Step
	var finished sql.NullTime
	if err := row.Scan(
		&st.ID, &st.ProvisioningID, &st.Seq, &st.Attempt, &st.Kind, &st.ResourceType, &st.SKUCode, &st.Name, &st.Status,
		&st.ErrorMessage, &st.CompensateStatus, &st.CompensateError, &st.StartedAt, &finished,
	); err != nil {
		return Step{}, err
	}
	if finished.Valid {
		st.FinishedAt = finished.Time
		st.HasFinished = true
	}
	return st, nil
}
