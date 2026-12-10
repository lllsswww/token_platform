package store

import (
	"time"
)

// QualityScore is a score attached to a finished request. It is not usage
// and it is not a charge.
type QualityScore struct {
	ID        int64     `json:"id"`
	RequestID string    `json:"request_id"`
	TenantID  int64     `json:"tenant_id"`
	Name      string    `json:"name"`
	Value     string    `json:"value"`
	Source    string    `json:"source"`
	Writer    string    `json:"writer"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) InsertQualityScore(row QualityScore) (QualityScore, error) {
	res, err := s.DB.Exec(`
		INSERT INTO quality_score (request_id, tenant_id, name, value, source, writer, note)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		row.RequestID, row.TenantID, row.Name, row.Value, row.Source, row.Writer, row.Note)
	if err != nil {
		return QualityScore{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return QualityScore{}, err
	}
	return s.GetQualityScore(id)
}

func (s *Store) GetQualityScore(id int64) (QualityScore, error) {
	var row QualityScore
	err := s.DB.QueryRow(`
		SELECT id, request_id, tenant_id, name, value, source, writer, note, created_at
		FROM quality_score WHERE id = ?`, id).Scan(
		&row.ID, &row.RequestID, &row.TenantID, &row.Name, &row.Value, &row.Source, &row.Writer, &row.Note, &row.CreatedAt)
	return row, err
}

// ListQualityScores returns every score for a request, newest first.
func (s *Store) ListQualityScores(requestID string) ([]QualityScore, error) {
	rows, err := s.DB.Query(`
		SELECT id, request_id, tenant_id, name, value, source, writer, note, created_at
		FROM quality_score WHERE request_id = ?
		ORDER BY id DESC`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QualityScore, 0)
	for rows.Next() {
		var row QualityScore
		if err := rows.Scan(&row.ID, &row.RequestID, &row.TenantID, &row.Name, &row.Value, &row.Source, &row.Writer, &row.Note, &row.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
