package store

import (
	"database/sql"
	"strings"
	"time"
)

type TokenBlacklist struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	TokenHash   string     `json:"token_hash,omitempty"`
	TokenPrefix string     `json:"token_prefix,omitempty"`
	Reason      string     `json:"reason,omitempty"`
	ExpireAt    *time.Time `json:"expire_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func (s *Store) ListTokenBlacklist() ([]TokenBlacklist, error) {
	rows, err := s.DB.Query(`
		SELECT id, kind, IFNULL(token_hash, ''), IFNULL(token_prefix, ''), IFNULL(reason, ''), expire_at, created_at
		FROM token_blacklist
		WHERE expire_at IS NULL OR expire_at > CURRENT_TIMESTAMP(3)
		ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TokenBlacklist, 0)
	for rows.Next() {
		var row TokenBlacklist
		var exp sql.NullTime
		if err := rows.Scan(&row.ID, &row.Kind, &row.TokenHash, &row.TokenPrefix, &row.Reason, &exp, &row.CreatedAt); err != nil {
			return nil, err
		}
		row.ExpireAt = timePtr(exp)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) TenantHasTokenHash(tenantID int64, hash string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM token WHERE tenant_id = ? AND token_hash = ?`, tenantID, hash).Scan(&n)
	return n > 0, err
}

func (s *Store) GetTokenBlacklist(id int64) (TokenBlacklist, error) {
	var row TokenBlacklist
	var exp sql.NullTime
	err := s.DB.QueryRow(`
		SELECT id, kind, IFNULL(token_hash, ''), IFNULL(token_prefix, ''), IFNULL(reason, ''), expire_at, created_at
		FROM token_blacklist WHERE id = ?`, id).Scan(
		&row.ID, &row.Kind, &row.TokenHash, &row.TokenPrefix, &row.Reason, &exp, &row.CreatedAt)
	if err != nil {
		return TokenBlacklist{}, err
	}
	row.ExpireAt = timePtr(exp)
	return row, nil
}

func (s *Store) AddTokenBlacklist(row TokenBlacklist) (int64, error) {
	kind := strings.ToLower(strings.TrimSpace(row.Kind))
	if kind != "hash" && kind != "prefix" {
		kind = "hash"
	}
	res, err := s.DB.Exec(`
		INSERT INTO token_blacklist (kind, token_hash, token_prefix, reason, expire_at)
		VALUES (?, ?, ?, ?, ?)`,
		kind, emptyToNil(row.TokenHash), emptyToNil(row.TokenPrefix), emptyToNil(row.Reason), nullTime(row.ExpireAt))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteTokenBlacklist(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM token_blacklist WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) HashBlacklisted(hash, prefix string) (bool, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	prefix = strings.TrimSpace(prefix)
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM token_blacklist
		WHERE (expire_at IS NULL OR expire_at > CURRENT_TIMESTAMP(3))
		  AND (
		    (kind = 'hash' AND token_hash = ?)
		    OR (kind = 'prefix' AND token_prefix = ? AND ? <> '')
		  )`, hash, prefix, prefix).Scan(&n)
	return n > 0, err
}

func emptyToNil(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}
