package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"token_system/internal/auth"
)

// Login records, agreement acceptance and password-reset links. The login record is
// kept apart from admin_audit: login, SMS and registration have no admin actor.

const loginLogKeepDays = 180

var ErrResetToken = errors.New("reset token invalid")
var ErrResetLimited = errors.New("reset limited")

func (s *Store) ensureLoginTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS auth_login_log (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  user_id BIGINT NOT NULL DEFAULT 0,
		  login_name VARCHAR(128) NOT NULL DEFAULT '',
		  entry VARCHAR(16) NOT NULL DEFAULT '',
		  method VARCHAR(16) NOT NULL DEFAULT '',
		  result VARCHAR(16) NOT NULL,
		  reason VARCHAR(32) NOT NULL DEFAULT '',
		  ip VARCHAR(64) NOT NULL DEFAULT '',
		  request_id VARCHAR(64) NOT NULL DEFAULT '',
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  INDEX idx_login_log_user (user_id, id),
		  INDEX idx_login_log_created (created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS user_agreement (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  user_id BIGINT NOT NULL,
		  tenant_id BIGINT NOT NULL DEFAULT 0,
		  doc_version VARCHAR(32) NOT NULL,
		  ip VARCHAR(64) NOT NULL DEFAULT '',
		  accepted_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_user_agreement (user_id, doc_version)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS password_reset_token (
		  id BIGINT PRIMARY KEY AUTO_INCREMENT,
		  user_id BIGINT NOT NULL,
		  token_hash CHAR(64) NOT NULL,
		  expire_at DATETIME(3) NOT NULL,
		  consumed_at DATETIME(3) NULL,
		  created_at DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
		  UNIQUE KEY uk_password_reset_hash (token_hash),
		  INDEX idx_password_reset_user (user_id, created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return fmt.Errorf("migrate login tables: %w", err)
		}
	}
	return nil
}

// LoginLogRow is one sign-in attempt. UserID is 0 when the name matched no account.
type LoginLogRow struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	UserName  string    `json:"user_name,omitempty"`
	LoginName string    `json:"login_name,omitempty"`
	Entry     string    `json:"entry"`
	Method    string    `json:"method"`
	Result    string    `json:"result"`
	Reason    string    `json:"reason,omitempty"`
	IP        string    `json:"ip,omitempty"`
	RequestID string    `json:"request_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ResolveLoginUserID finds the account a typed login name points at, the way the
// password login does (name, then email, then phone). It only labels a failed attempt
// in the login record. 0 means no account.
func (s *Store) ResolveLoginUserID(name string) int64 {
	name = strings.TrimSpace(name)
	if s == nil || s.DB == nil || name == "" {
		return 0
	}
	if u, err := s.GetAdminUserByName(name); err == nil {
		return u.ID
	}
	if strings.Contains(name, "@") {
		if u, err := s.GetAdminUserByEmail(strings.ToLower(name)); err == nil {
			return u.ID
		}
	}
	if phone, err := auth.NormalizePhone(name); err == nil {
		if u, err := s.GetAdminUserByPhone(phone); err == nil {
			return u.ID
		}
	}
	return 0
}

// AppendLoginLog never fails a login: callers log the error and go on.
func (s *Store) AppendLoginLog(row LoginLogRow) error {
	if s == nil || s.DB == nil {
		return nil
	}
	if row.Result == "" {
		row.Result = "ok"
	}
	row.LoginName = cutRunes(strings.TrimSpace(row.LoginName), 128)
	row.Entry = cutRunes(row.Entry, 16)
	row.Method = cutRunes(row.Method, 16)
	row.Result = cutRunes(row.Result, 16)
	row.Reason = cutRunes(row.Reason, 32)
	row.IP = cutRunes(row.IP, 64)
	row.RequestID = cutRunes(row.RequestID, 64)
	res, err := s.DB.Exec(`
		INSERT INTO auth_login_log (user_id, login_name, entry, method, result, reason, ip, request_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		row.UserID, row.LoginName, row.Entry, row.Method, row.Result, row.Reason, row.IP, row.RequestID)
	if err != nil {
		return err
	}
	// Keep the table bounded without a scheduler: every thousandth row trims old ones.
	if id, ierr := res.LastInsertId(); ierr == nil && id%1000 == 0 {
		cut := time.Now().AddDate(0, 0, -loginLogKeepDays)
		_, _ = s.DB.Exec(`DELETE FROM auth_login_log WHERE created_at < ? LIMIT 10000`, cut)
	}
	return nil
}

type LoginLogQuery struct {
	UserID   int64
	Entry    string
	Result   string
	From     time.Time // inclusive, zero means unbounded
	To       time.Time // exclusive, zero means unbounded
	Page     int
	PageSize int
}

func (s *Store) ListLoginLog(q LoginLogQuery) ([]LoginLogRow, int, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		q.PageSize = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if q.UserID > 0 {
		where = append(where, "l.user_id = ?")
		args = append(args, q.UserID)
	}
	if e := strings.TrimSpace(q.Entry); e != "" {
		where = append(where, "l.entry = ?")
		args = append(args, e)
	}
	if r := strings.TrimSpace(q.Result); r != "" {
		where = append(where, "l.result = ?")
		args = append(args, r)
	}
	if !q.From.IsZero() {
		where = append(where, "l.created_at >= ?")
		args = append(args, q.From)
	}
	if !q.To.IsZero() {
		where = append(where, "l.created_at < ?")
		args = append(args, q.To)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM auth_login_log l WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := s.DB.Query(`
		SELECT l.id, l.user_id, IFNULL(u.name, ''), l.login_name, l.entry, l.method, l.result, l.reason,
		       l.ip, l.request_id, l.created_at
		FROM auth_login_log l
		LEFT JOIN admin_user u ON u.id = l.user_id
		WHERE `+clause+`
		ORDER BY l.id DESC
		LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]LoginLogRow, 0)
	for rows.Next() {
		var r LoginLogRow
		if err := rows.Scan(&r.ID, &r.UserID, &r.UserName, &r.LoginName, &r.Entry, &r.Method, &r.Result, &r.Reason,
			&r.IP, &r.RequestID, &r.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// RecordAgreement stores that a user accepted this agreement version. A second call
// for the same user and version changes nothing, so a replayed registration is safe.
func (s *Store) RecordAgreement(userID, tenantID int64, version, ip string) error {
	version = cutRunes(strings.TrimSpace(version), 32)
	if s == nil || s.DB == nil || userID <= 0 || version == "" {
		return nil
	}
	_, err := s.DB.Exec(`
		INSERT INTO user_agreement (user_id, tenant_id, doc_version, ip)
		VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE user_id = user_id`, userID, tenantID, version, cutRunes(ip, 64))
	return err
}

// SavePasswordReset stores a new reset link and retires the earlier unused ones, so only
// the newest link works. One link per minute per user.
func (s *Store) SavePasswordReset(userID int64, tokenHash string, expire time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var n int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM password_reset_token
		WHERE user_id = ? AND created_at >= ?`, userID, time.Now().Add(-60*time.Second)).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrResetLimited
	}
	if _, err := tx.Exec(`
		UPDATE password_reset_token SET consumed_at = CURRENT_TIMESTAMP(3)
		WHERE user_id = ? AND consumed_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO password_reset_token (user_id, token_hash, expire_at) VALUES (?, ?, ?)`,
		userID, tokenHash, expire); err != nil {
		return err
	}
	return tx.Commit()
}

// ConsumePasswordReset spends a link and returns its user. A spent, expired or unknown
// link is ErrResetToken.
func (s *Store) ConsumePasswordReset(tokenHash string) (int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var id, userID int64
	var expire time.Time
	var consumed sql.NullTime
	err = tx.QueryRow(`
		SELECT id, user_id, expire_at, consumed_at FROM password_reset_token
		WHERE token_hash = ? FOR UPDATE`, tokenHash).Scan(&id, &userID, &expire, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrResetToken
	}
	if err != nil {
		return 0, err
	}
	if consumed.Valid || !expire.After(time.Now()) {
		return 0, ErrResetToken
	}
	if _, err := tx.Exec(`UPDATE password_reset_token SET consumed_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, id); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return userID, nil
}

// ResetAdminPassword writes a password for any status of user. With forceChange the
// account must set its own password at the next sign-in. It is for operator-set
// passwords; a user changing their own password goes through SetPassword.
func (s *Store) ResetAdminPassword(userID int64, passwordHash string, forceChange bool) error {
	flag := 0
	if forceChange {
		flag = 1
	}
	res, err := s.DB.Exec(`
		UPDATE admin_user SET password_hash = ?, must_change_password = ? WHERE id = ? AND idp_id IS NULL`,
		passwordHash, flag, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// HasActiveTenantBinding reports whether the account belongs to a customer tenant.
// Customer accounts keep their API keys behind must_change_password (the gateway
// rejects keys of an account that still has to change its password), so an
// operator-set password must not flip that flag on them.
func (s *Store) HasActiveTenantBinding(userID int64) (bool, error) {
	var n int
	if err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding WHERE user_id = ? AND status = 'active'`, userID).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}
