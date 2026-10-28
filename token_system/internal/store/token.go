package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"
)

const tokenSelectCols = `
		t.id, t.tenant_id, n.name, n.status, t.user_id, t.name, t.token_hash, t.token_prefix,
		t.status, t.expire_at, t.last_used_at, t.allowed_models, t.ip_allowlist, t.rotated_from_id,
		t.rotate_expire_at, t.created_at, t.updated_at, t.revoked_at,
		(SELECT IFNULL(NULLIF(ou.display_name, ''), IFNULL(ou.email, '')) FROM admin_user ou WHERE ou.id = t.user_id),
		(SELECT p.token_hash FROM token p WHERE p.rotated_from_id = t.id OR t.rotated_from_id = p.id ORDER BY p.id DESC LIMIT 1)`

type Token struct {
	ID             int64      `json:"id"`
	TenantID       int64      `json:"tenant_id"`
	TenantName     string     `json:"tenant_name,omitempty"`
	TenantStatus   string     `json:"tenant_status,omitempty"`
	UserID         *int64     `json:"user_id,omitempty"`
	Name           string     `json:"name"`
	TokenHash      string     `json:"-"`
	TokenPrefix    string     `json:"token_prefix"`
	Status         string     `json:"status"`
	ExpireAt       *time.Time `json:"expire_at,omitempty"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty"`
	AllowedModels  []string   `json:"allowed_models,omitempty"`
	IPAllowlist    []string   `json:"ip_allowlist,omitempty"`
	RotatedFromID  *int64     `json:"rotated_from_id,omitempty"`
	RotateExpireAt *time.Time `json:"rotate_expire_at,omitempty"`
	RotatePeerHash string     `json:"-"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	RevokedAt      *time.Time `json:"revoked_at,omitempty"`
	OwnerName      string     `json:"owner_name,omitempty"`
}

type TokenLookup struct {
	TokenID         int64
	TenantID        int64
	UserID          int64
	Status          string
	ExpireAt        *time.Time
	TenantStatus    string
	TenantReason    string
	CIDRs           []string
	RotatePeerHash  string
	RotateExpireAt  *time.Time
	TokenPrefix     string
	PasswordPending bool
}

var tokenStatusFilter = map[string]struct{}{
	"pending":  {},
	"active":   {},
	"frozen":   {},
	"expired":  {},
	"revoked":  {},
	"rotating": {},
}

func (s *Store) ListTokens(status string, tenantID int64) ([]Token, error) {
	return s.ListTokensOwned(status, tenantID, 0)
}

func (s *Store) ListTokensOwned(status string, tenantID, ownerUserID int64) ([]Token, error) {
	q := `SELECT ` + tokenSelectCols + `
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id`
	args := make([]any, 0, 3)
	where := make([]string, 0, 3)
	if _, ok := tokenStatusFilter[status]; ok {
		where = append(where, `t.status = ?`)
		args = append(args, status)
	} else {
		where = append(where, `t.status <> 'revoked'`)
	}
	if tenantID > 0 {
		where = append(where, `t.tenant_id = ?`)
		args = append(args, tenantID)
	}
	if ownerUserID > 0 {
		where = append(where, `t.user_id = ?`)
		args = append(args, ownerUserID)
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
	row := s.DB.QueryRow(`SELECT `+tokenSelectCols+`
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id
		WHERE t.id = ?`, id)
	return scanToken(row)
}

func (s *Store) CreateToken(tok Token) (int64, error) {
	status := strings.TrimSpace(tok.Status)
	if status == "" {
		status = "active"
	}
	res, err := s.DB.Exec(`
		INSERT INTO token (tenant_id, user_id, name, token_hash, token_prefix, status, expire_at, allowed_models, ip_allowlist, rotated_from_id, rotate_expire_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		tok.TenantID, tok.UserID, tok.Name, tok.TokenHash, tok.TokenPrefix, status, nullTime(tok.ExpireAt),
		marshalModels(tok.AllowedModels), marshalModels(tok.IPAllowlist), tok.RotatedFromID, nullTime(tok.RotateExpireAt))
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

func (s *Store) FreezeToken(id int64) error {
	return s.setTokenStatus(id, "frozen", []string{"pending", "active", "rotating"})
}

func (s *Store) UnfreezeToken(id int64) error {
	return s.setTokenStatus(id, "active", []string{"frozen"})
}

func (s *Store) ActivatePending(id int64) error {
	res, err := s.DB.Exec(`UPDATE token SET status = 'active' WHERE id = ? AND status = 'pending'`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var status string
		err = s.DB.QueryRow(`SELECT status FROM token WHERE id = ?`, id).Scan(&status)
		if err != nil {
			return err
		}
		if status != "pending" && status != "active" {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) setTokenStatus(id int64, next string, from []string) error {
	placeholders := strings.Repeat("?,", len(from))
	placeholders = strings.TrimSuffix(placeholders, ",")
	args := make([]any, 0, 2+len(from))
	args = append(args, next, id)
	for _, st := range from {
		args = append(args, st)
	}
	res, err := s.DB.Exec(`UPDATE token SET status = ? WHERE id = ? AND status IN (`+placeholders+`)`, args...)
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
	return sql.ErrNoRows
}

func (s *Store) UpdateTokenModels(id int64, models []string) error {
	return s.updateTokenFields(id, `allowed_models = ?`, marshalModels(models))
}

func (s *Store) UpdateTokenCIDRs(id int64, cidrs []string) error {
	return s.updateTokenFields(id, `ip_allowlist = ?`, marshalModels(cidrs))
}

func (s *Store) UpdateTokenMeta(id int64, models, cidrs []string) error {
	return s.updateTokenFields(id, `allowed_models = ?, ip_allowlist = ?`, marshalModels(models), marshalModels(cidrs))
}

func (s *Store) updateTokenFields(id int64, setSQL string, args ...any) error {
	all := append(args, id)
	res, err := s.DB.Exec(`UPDATE token SET `+setSQL+` WHERE id = ? AND status <> 'revoked'`, all...)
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

func (s *Store) RotateToken(old Token, newHash, newPrefix string, graceUntil time.Time) (int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`
		UPDATE token SET status = 'rotating', rotate_expire_at = ?
		WHERE id = ? AND status IN ('active', 'pending', 'rotating')`, graceUntil, old.ID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, sql.ErrNoRows
	}
	ins, err := tx.Exec(`
		INSERT INTO token (tenant_id, user_id, name, token_hash, token_prefix, status, expire_at, allowed_models, ip_allowlist, rotated_from_id)
		VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?)`,
		old.TenantID, old.UserID, old.Name, newHash, newPrefix, nullTime(old.ExpireAt),
		marshalModels(old.AllowedModels), marshalModels(old.IPAllowlist), old.ID)
	if err != nil {
		return 0, err
	}
	newID, err := ins.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return newID, nil
}

func (s *Store) ListTokenScopes() ([]TokenScope, error) {
	rows, err := s.DB.Query(`
		SELECT id, allowed_models FROM token
		WHERE status IN ('active', 'pending', 'rotating') AND allowed_models IS NOT NULL`)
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
	var expire, rotateExp sql.NullTime
	var cidrs sql.NullString
	var peer sql.NullString
	var pending int
	err := s.DB.QueryRow(`
		SELECT t.id, t.tenant_id, IFNULL(t.user_id, 0), t.status, t.expire_at, n.status, IFNULL(n.status_reason, ''), t.ip_allowlist, t.rotate_expire_at, t.token_prefix,
		       (SELECT p.token_hash FROM token p WHERE p.rotated_from_id = t.id OR t.rotated_from_id = p.id ORDER BY p.id DESC LIMIT 1),
		       IFNULL(au.must_change_password, 0)
		FROM token t
		JOIN tenant n ON n.id = t.tenant_id
		LEFT JOIN admin_user au ON au.id = t.user_id
		WHERE t.token_hash = ?`, hash).Scan(
		&rec.TokenID, &rec.TenantID, &rec.UserID, &rec.Status, &expire, &rec.TenantStatus, &rec.TenantReason, &cidrs, &rotateExp, &rec.TokenPrefix, &peer, &pending)
	if err != nil {
		return TokenLookup{}, err
	}
	rec.TenantStatus = NormalizeTenantStatus(rec.TenantStatus)
	if expire.Valid {
		t := expire.Time
		rec.ExpireAt = &t
	}
	if rotateExp.Valid {
		t := rotateExp.Time
		rec.RotateExpireAt = &t
	}
	rec.CIDRs = unmarshalModels(cidrs)
	if peer.Valid {
		rec.RotatePeerHash = peer.String
	}
	rec.PasswordPending = pending == 1
	return rec, nil
}

func (s *Store) ListTokenHashesByUser(userID int64) ([]string, error) {
	rows, err := s.DB.Query(`SELECT token_hash FROM token WHERE user_id = ?`, userID)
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

func (s *Store) ExpireDueTokens(now time.Time) ([]string, error) {
	rows, err := s.DB.Query(`
		SELECT token_hash FROM token
		WHERE expire_at IS NOT NULL AND expire_at <= ? AND status IN ('pending','active','frozen','rotating')`, now)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return nil, err
		}
		hashes = append(hashes, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(hashes) == 0 {
		return hashes, nil
	}
	if _, err := s.DB.Exec(`
		UPDATE token SET status = 'expired'
		WHERE expire_at IS NOT NULL AND expire_at <= ? AND status IN ('pending','active','frozen','rotating')`, now); err != nil {
		return nil, err
	}
	return hashes, nil
}

func (s *Store) FinishRotateGrace(now time.Time) ([]string, error) {
	rows, err := s.DB.Query(`
		SELECT token_hash FROM token
		WHERE status = 'rotating' AND rotate_expire_at IS NOT NULL AND rotate_expire_at <= ?`, now)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return nil, err
		}
		hashes = append(hashes, h)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(hashes) == 0 {
		return hashes, nil
	}
	if _, err := s.DB.Exec(`
		UPDATE token SET status = 'revoked', revoked_at = CURRENT_TIMESTAMP(3)
		WHERE status = 'rotating' AND rotate_expire_at IS NOT NULL AND rotate_expire_at <= ?`, now); err != nil {
		return nil, err
	}
	return hashes, nil
}

func scanToken(sc scanner) (Token, error) {
	var tok Token
	var userID, rotatedFrom sql.NullInt64
	var expire, lastUsed, revoked, rotateExp sql.NullTime
	var models, cidrs, peer, owner sql.NullString
	err := sc.Scan(
		&tok.ID, &tok.TenantID, &tok.TenantName, &tok.TenantStatus, &userID, &tok.Name, &tok.TokenHash, &tok.TokenPrefix,
		&tok.Status, &expire, &lastUsed, &models, &cidrs, &rotatedFrom, &rotateExp, &tok.CreatedAt, &tok.UpdatedAt, &revoked, &owner, &peer,
	)
	if err != nil {
		return Token{}, err
	}
	if userID.Valid {
		v := userID.Int64
		tok.UserID = &v
	}
	if rotatedFrom.Valid {
		v := rotatedFrom.Int64
		tok.RotatedFromID = &v
	}
	tok.ExpireAt = timePtr(expire)
	tok.LastUsedAt = timePtr(lastUsed)
	tok.RevokedAt = timePtr(revoked)
	tok.RotateExpireAt = timePtr(rotateExp)
	tok.AllowedModels = unmarshalModels(models)
	tok.IPAllowlist = unmarshalModels(cidrs)
	if peer.Valid {
		tok.RotatePeerHash = peer.String
	}
	if owner.Valid {
		tok.OwnerName = owner.String
	}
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

func TokenStatusOK(status string) bool {
	_, ok := tokenStatusFilter[status]
	return ok
}

func NormalizeCIDRs(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			ip := net.ParseIP(item)
			if ip == nil {
				return nil, errors.New("invalid cidr: " + item)
			}
			if ip.To4() != nil {
				item += "/32"
			} else {
				item += "/128"
			}
		}
		if _, _, err := net.ParseCIDR(item); err != nil {
			return nil, errors.New("invalid cidr: " + item)
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out, nil
}

var ErrTokenStatus = errors.New("invalid token status")
