package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type Token struct {
	ID            int64      `json:"id"`
	TenantID      int64      `json:"tenant_id"`
	TenantName    string     `json:"tenant_name,omitempty"`
	TenantStatus  string     `json:"tenant_status,omitempty"`
	UserID        *int64     `json:"user_id,omitempty"`
	Name          string     `json:"name"`
	TokenHash     string     `json:"-"`
	TokenPrefix   string     `json:"token_prefix"`
	Status        string     `json:"status"`
	ExpireAt      *time.Time `json:"expire_at,omitempty"`
	LastUsedAt    *time.Time `json:"last_used_at,omitempty"`
	AllowedModels []string   `json:"allowed_models,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	RevokedAt     *time.Time `json:"revoked_at,omitempty"`
}

type TokenLookup struct {
	TokenID      int64
	TenantID     int64
	Status       string
	ExpireAt     *time.Time
	TenantStatus string
}

func (s *Store) ListTokens(status string, tenantID int64) ([]Token, error) {
	q := `
		SELECT t.id, t.tenant_id, n.name, n.status, t.user_id, t.name, t.token_hash, t.token_prefix,
		       t.status, t.expire_at, t.last_used_at, t.allowed_models, t.created_at, t.updated_at, t.revoked_at
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id`
	args := make([]any, 0, 2)
	where := make([]string, 0, 2)
	if status == "active" || status == "revoked" {
		where = append(where, `t.status = ?`)
		args = append(args, status)
	}
	if tenantID > 0 {
		where = append(where, `t.tenant_id = ?`)
		args = append(args, tenantID)
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY t.id DESC`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Token, 0)
	for rows.Next() {
		tok, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (s *Store) GetToken(id int64) (Token, error) {
	row := s.DB.QueryRow(`
		SELECT t.id, t.tenant_id, n.name, n.status, t.user_id, t.name, t.token_hash, t.token_prefix,
		       t.status, t.expire_at, t.last_used_at, t.allowed_models, t.created_at, t.updated_at, t.revoked_at
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id
		WHERE t.id = ?`, id)
	return scanToken(row)
}

func (s *Store) CreateToken(tok Token) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO token (tenant_id, user_id, name, token_hash, token_prefix, status, expire_at, allowed_models)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		tok.TenantID, tok.UserID, tok.Name, tok.TokenHash, tok.TokenPrefix, tok.Status, nullTime(tok.ExpireAt), marshalModels(tok.AllowedModels))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) RevokeToken(id int64) error {
	res, err := s.DB.Exec(`
		UPDATE token
		SET status = 'revoked', revoked_at = CURRENT_TIMESTAMP(3)
		WHERE id = ? AND status <> 'revoked'`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM token WHERE id = ?`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) UpdateTokenModels(id int64, models []string) error {
	res, err := s.DB.Exec(`UPDATE token SET allowed_models = ? WHERE id = ? AND status <> 'revoked'`, marshalModels(models), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		return nil
	}
	var status string
	err = s.DB.QueryRow(`SELECT status FROM token WHERE id = ?`, id).Scan(&status)
	if err != nil {
		return err
	}
	if status == "revoked" {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListTokenScopes() ([]TokenScope, error) {
	rows, err := s.DB.Query(`
		SELECT id, allowed_models FROM token
		WHERE status = 'active' AND allowed_models IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TokenScope, 0)
	for rows.Next() {
		var id int64
		var raw sql.NullString
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		models := unmarshalModels(raw)
		if len(models) == 0 {
			continue
		}
		out = append(out, TokenScope{TokenID: id, Models: models})
	}
	return out, rows.Err()
}

type TokenScope struct {
	TokenID int64
	Models  []string
}

func (s *Store) LookupByHash(hash string) (TokenLookup, error) {
	var rec TokenLookup
	var expire sql.NullTime
	err := s.DB.QueryRow(`
		SELECT t.id, t.tenant_id, t.status, t.expire_at, n.status
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id
		WHERE t.token_hash = ?`, hash).Scan(&rec.TokenID, &rec.TenantID, &rec.Status, &expire, &rec.TenantStatus)
	if err != nil {
		return TokenLookup{}, err
	}
	if expire.Valid {
		t := expire.Time
		rec.ExpireAt = &t
	}
	return rec, nil
}

func (s *Store) ListTokenHashesByTenant(tenantID int64) ([]string, error) {
	rows, err := s.DB.Query(`SELECT token_hash FROM token WHERE tenant_id = ?`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) TouchLastUsed(id int64) error {
	_, err := s.DB.Exec(`UPDATE token SET last_used_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, id)
	return err
}

func scanToken(sc scanner) (Token, error) {
	var tok Token
	var userID sql.NullInt64
	var expire, lastUsed, revoked sql.NullTime
	var models sql.NullString
	err := sc.Scan(
		&tok.ID, &tok.TenantID, &tok.TenantName, &tok.TenantStatus, &userID, &tok.Name, &tok.TokenHash, &tok.TokenPrefix,
		&tok.Status, &expire, &lastUsed, &models, &tok.CreatedAt, &tok.UpdatedAt, &revoked,
	)
	if err != nil {
		return Token{}, err
	}
	if userID.Valid {
		v := userID.Int64
		tok.UserID = &v
	}
	tok.ExpireAt = timePtr(expire)
	tok.LastUsedAt = timePtr(lastUsed)
	tok.RevokedAt = timePtr(revoked)
	tok.AllowedModels = unmarshalModels(models)
	return tok, nil
}

func marshalModels(models []string) any {
	clean := normalizeModels(models)
	if len(clean) == 0 {
		return nil
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return nil
	}
	return string(b)
}

func unmarshalModels(raw sql.NullString) []string {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" || raw.String == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw.String), &out); err != nil {
		return nil
	}
	return normalizeModels(out)
}

func normalizeModels(models []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(models))
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if _, ok := seen[m]; ok {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out
}

func timePtr(n sql.NullTime) *time.Time {
	if !n.Valid {
		return nil
	}
	t := n.Time
	return &t
}

func nullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}
