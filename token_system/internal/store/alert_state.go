package store

import (
	"context"
	"database/sql"
	"time"
)

// AlertState is one alert id. The same id is updated in place: a second
// occurrence raises Count and keeps FirstSeen for this episode. SilenceUntil
// stops notifications until that instant; a zero SilenceUntil means not silenced.
type AlertState struct {
	AlertID      string
	Source       string
	FirstSeen    time.Time
	LastSeen     time.Time
	Count        int
	SilenceUntil time.Time
	Firing       bool
	Notified     bool
	LastNotified time.Time
}

func (s *Store) LoadAlertStates(ctx context.Context) (map[string]AlertState, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT alert_id, source, first_seen, last_seen, count, silence_until, firing, notified, last_notified_at
		FROM alert_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]AlertState{}
	for rows.Next() {
		var row AlertState
		var first, last, silence, notifiedAt sql.NullTime
		var firing, notified int
		if err := rows.Scan(&row.AlertID, &row.Source, &first, &last, &row.Count, &silence, &firing, &notified, &notifiedAt); err != nil {
			return nil, err
		}
		row.FirstSeen = first.Time
		row.LastSeen = last.Time
		row.SilenceUntil = silence.Time
		row.LastNotified = notifiedAt.Time
		row.Firing = firing != 0
		row.Notified = notified != 0
		out[row.AlertID] = row
	}
	return out, rows.Err()
}

// SaveAlertStates upserts the rows an evaluation changed. SilenceUntil is
// written too, because the caller holds the values it just decided from.
func (s *Store) SaveAlertStates(ctx context.Context, rows []AlertState) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, row := range rows {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO alert_state (
			  alert_id, source, first_seen, last_seen, count, silence_until, firing, notified, last_notified_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
			  source = VALUES(source),
			  first_seen = VALUES(first_seen),
			  last_seen = VALUES(last_seen),
			  count = VALUES(count),
			  silence_until = VALUES(silence_until),
			  firing = VALUES(firing),
			  notified = VALUES(notified),
			  last_notified_at = VALUES(last_notified_at)`,
			row.AlertID, row.Source, alertTimeArg(row.FirstSeen), alertTimeArg(row.LastSeen), row.Count, alertTimeArg(row.SilenceUntil),
			alertBoolArg(row.Firing), alertBoolArg(row.Notified), alertTimeArg(row.LastNotified)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetAlertSilence sets or clears the silence deadline for an alert id.
// A row is created when the id has never fired, so a later episode stays quiet.
// clear writes NULL and leaves count and first_seen alone.
func (s *Store) SetAlertSilence(ctx context.Context, id string, until time.Time, clear bool) error {
	var silence any
	if !clear {
		silence = alertTimeArg(until)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO alert_state (alert_id, source, count, silence_until, firing, notified)
		VALUES (?, '', 0, ?, 0, 0)
		ON DUPLICATE KEY UPDATE silence_until = VALUES(silence_until)`, id, silence)
	return err
}

func alertTimeArg(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Truncate(time.Millisecond)
}

func alertBoolArg(v bool) int {
	if v {
		return 1
	}
	return 0
}
