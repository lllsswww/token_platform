package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// AuditRow is one append-only admin_audit row.
// BeforeJSON and AfterJSON hold already-redacted JSON text; empty means NULL.
type AuditRow struct {
	ID          int64     `json:"id"`
	ActorUserID int64     `json:"actor_user_id"`
	ActorName   string    `json:"actor_name,omitempty"`
	Action      string    `json:"action"`
	TargetType  string    `json:"target_type"`
	TargetID    string    `json:"target_id"`
	Result      string    `json:"result"`
	IP          string    `json:"ip,omitempty"`
	RequestID   string    `json:"request_id,omitempty"`
	TenantID    int64     `json:"tenant_id,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	BeforeJSON  string    `json:"before_json,omitempty"`
	AfterJSON   string    `json:"after_json,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

func cutRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

func auditJSONArg(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" || !json.Valid([]byte(raw)) {
		return nil
	}
	return raw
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
	row.IP = cutRunes(row.IP, 64)
	row.RequestID = cutRunes(row.RequestID, 64)
	row.Reason = cutRunes(row.Reason, 255)
	_, err := s.DB.Exec(`
		INSERT INTO admin_audit
		  (actor_user_id, action, target_type, target_id, result, ip, request_id, tenant_id, reason, before_json, after_json)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.ActorUserID, row.Action, row.TargetType, row.TargetID, row.Result,
		row.IP, row.RequestID, row.TenantID, row.Reason, auditJSONArg(row.BeforeJSON), auditJSONArg(row.AfterJSON))
	return err
}

type AuditQuery struct {
	ActorUserID int64
	Action      string
	Page        int
	PageSize    int
	// From (inclusive) and To (exclusive) bound created_at; zero means no bound.
	From time.Time
	To   time.Time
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
	if !q.From.IsZero() {
		where = append(where, "a.created_at >= ?")
		args = append(args, q.From)
	}
	if !q.To.IsZero() {
		where = append(where, "a.created_at < ?")
		args = append(args, q.To)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit a WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.DB.Query(`
		SELECT a.id, a.actor_user_id, IFNULL(u.name, ''), a.action, a.target_type, a.target_id, a.result,
		       a.ip, a.request_id, a.tenant_id, a.reason,
		       CAST(a.before_json AS CHAR), CAST(a.after_json AS CHAR), a.created_at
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
		var before, after sql.NullString
		if err := rows.Scan(&row.ID, &row.ActorUserID, &row.ActorName, &row.Action, &row.TargetType, &row.TargetID, &row.Result,
			&row.IP, &row.RequestID, &row.TenantID, &row.Reason, &before, &after, &row.CreatedAt); err != nil {
			return nil, 0, err
		}
		row.BeforeJSON = before.String
		row.AfterJSON = after.String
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
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM provisioning_job), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM gateway_route_policy), 0),
				IFNULL((SELECT ROUND(UNIX_TIMESTAMP(MAX(updated_at))*1000) FROM channel_credential), 0)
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
			(SELECT COUNT(*) FROM provisioning_job),
			':',
			(SELECT COUNT(*) FROM gateway_route_policy),
			':',
			(SELECT COUNT(*) FROM channel_credential)
		)`).Scan(&ver)
	if err != nil {
		return "0", err
	}
	if ver == "" {
		return "0", nil
	}
	return ver, nil
}
