package store

import (
	"strings"
	"time"
)

type AuditRow struct {
	ID          int64     `json:"id"`
	ActorUserID int64     `json:"actor_user_id"`
	ActorName   string    `json:"actor_name,omitempty"`
	Action      string    `json:"action"`
	TargetType  string    `json:"target_type"`
	TargetID    string    `json:"target_id"`
	Result      string    `json:"result"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Store) AppendAudit(row AuditRow) error {
	if s == nil || s.DB == nil {
		return nil
	}
	if row.Result == "" {
		row.Result = "ok"
	}
	if len(row.Action) > 64 {
		row.Action = row.Action[:64]
	}
	if len(row.TargetType) > 64 {
		row.TargetType = row.TargetType[:64]
	}
	if len(row.TargetID) > 128 {
		row.TargetID = row.TargetID[:128]
	}
	if len(row.Result) > 16 {
		row.Result = row.Result[:16]
	}
	_, err := s.DB.Exec(`
		INSERT INTO admin_audit (actor_user_id, action, target_type, target_id, result)
		VALUES (?, ?, ?, ?, ?)`,
		row.ActorUserID, row.Action, row.TargetType, row.TargetID, row.Result)
	return err
}

type AuditQuery struct {
	ActorUserID int64
	Action      string
	Page        int
	PageSize    int
}

func (s *Store) ListAudit(q AuditQuery) ([]AuditRow, int, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		q.PageSize = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if q.ActorUserID > 0 {
		where = append(where, "a.actor_user_id = ?")
		args = append(args, q.ActorUserID)
	}
	if strings.TrimSpace(q.Action) != "" {
		where = append(where, "a.action = ?")
		args = append(args, strings.TrimSpace(q.Action))
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit a WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.DB.Query(`
		SELECT a.id, a.actor_user_id, IFNULL(u.name, ''), a.action, a.target_type, a.target_id, a.result, a.created_at
		FROM admin_audit a
		LEFT JOIN admin_user u ON u.id = a.actor_user_id
		WHERE `+clause+`
		ORDER BY a.id DESC
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]AuditRow, 0)
	for rows.Next() {
		var row AuditRow
		if err := rows.Scan(&row.ID, &row.ActorUserID, &row.ActorName, &row.Action, &row.TargetType, &row.TargetID, &row.Result, &row.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, row)
	}
	return out, total, rows.Err()
}

func (s *Store) CountMismatchedBills() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM billing_record WHERE reconciliation_status = 'mismatched'`).Scan(&n)
	return n, err
}

func (s *Store) GPUUtilization() (used, capacity int, err error) {
	err = s.DB.QueryRow(`SELECT IFNULL(SUM(capacity), 0) FROM compute_pool WHERE status = 'active'`).Scan(&capacity)
	if err != nil {
		return 0, 0, err
	}
	err = s.DB.QueryRow(`SELECT IFNULL(SUM(gpu_count), 0) FROM compute_instance WHERE status = 'running'`).Scan(&used)
	return used, capacity, err
}

func (s *Store) SnapshotVersion() (string, error) {
	var ver string
	err := s.DB.QueryRow(`
		SELECT CONCAT(
			CAST(GREATEST(
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM channel), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM model_route), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM rate_limit_policy), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM quota_policy), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM request_validate_policy), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM safety_wordlist), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM safety_word), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM safety_rule), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM token), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM resource_instance), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM provisioning_job), 0)
			) AS CHAR),
			':',
			(SELECT COUNT(*) FROM channel),
			':',
			(SELECT COUNT(*) FROM model_route),
			':',
			(SELECT COUNT(*) FROM rate_limit_policy),
			':',
			(SELECT COUNT(*) FROM quota_policy),
			':',
			(SELECT COUNT(*) FROM request_validate_policy),
			':',
			(SELECT COUNT(*) FROM safety_wordlist),
			':',
			(SELECT COUNT(*) FROM safety_word),
			':',
			(SELECT COUNT(*) FROM safety_rule),
			':',
			(SELECT COUNT(*) FROM token),
			':',
			(SELECT COUNT(*) FROM resource_instance),
			':',
			(SELECT COUNT(*) FROM provisioning_job)
		)`).Scan(&ver)
	if err != nil {
		return "0", err
	}
	if ver == "" {
		return "0", nil
	}
	return ver, nil
}
