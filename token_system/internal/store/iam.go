package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"token_system/internal/auth"
)

var ErrRoleInUse = errors.New("role still has users")
var ErrDuplicate = errors.New("duplicate")

type AdminUser struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	PasswordHash string    `json:"-"`
	Status       string    `json:"status"`
	IdPID        *int64    `json:"idp_id,omitempty"`
	IdPSub       string    `json:"idp_sub,omitempty"`
	Email        string    `json:"email,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type AdminRole struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	UserCount int    `json:"user_count,omitempty"`
}

type Capability struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Module string `json:"module"`
}

type TenantBinding struct {
	UserID     int64     `json:"user_id"`
	TenantID   int64     `json:"tenant_id"`
	TenantName string    `json:"tenant_name,omitempty"`
	RoleCode   string    `json:"role_code"`
	IsDefault  bool      `json:"is_default"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func scanAdminUserRow(scanner interface {
	Scan(dest ...any) error
}) (auth.UserRow, error) {
	var u auth.UserRow
	var hash, email, sub sql.NullString
	var idpID sql.NullInt64
	err := scanner.Scan(&u.ID, &u.Name, &hash, &u.Status, &idpID, &sub, &email)
	if err != nil {
		return auth.UserRow{}, err
	}
	u.PasswordHash = hash.String
	u.Email = email.String
	u.IdPSub = sub.String
	if idpID.Valid {
		v := idpID.Int64
		u.IdPID = &v
	}
	return u, nil
}

func scanAdminUserRecord(scanner interface {
	Scan(dest ...any) error
}) (AdminUser, error) {
	var u AdminUser
	var hash, email, sub sql.NullString
	var idpID sql.NullInt64
	err := scanner.Scan(&u.ID, &u.Name, &hash, &u.Status, &idpID, &sub, &email, &u.CreatedAt)
	if err != nil {
		return AdminUser{}, err
	}
	u.PasswordHash = hash.String
	u.Email = email.String
	u.IdPSub = sub.String
	if idpID.Valid {
		v := idpID.Int64
		u.IdPID = &v
	}
	return u, nil
}

func (s *Store) GetAdminUserByName(name string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, password_hash, status, idp_id, idp_sub, email FROM admin_user WHERE name = ?`, name)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUser(id int64) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, password_hash, status, idp_id, idp_sub, email FROM admin_user WHERE id = ?`, id)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserByIdP(idpID int64, sub string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, password_hash, status, idp_id, idp_sub, email
		FROM admin_user WHERE idp_id = ? AND idp_sub = ?`, idpID, sub)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserRecord(id int64) (AdminUser, error) {
	row := s.DB.QueryRow(`
		SELECT id, name, password_hash, status, idp_id, idp_sub, email, created_at FROM admin_user WHERE id = ?`, id)
	return scanAdminUserRecord(row)
}

func (s *Store) ListUserRoles(userID int64) ([]auth.RoleRow, error) {
	rows, err := s.DB.Query(`
		SELECT r.id, r.code, r.name, r.status
		FROM admin_role r
		JOIN admin_user_role ur ON ur.role_id = r.id
		WHERE ur.user_id = ?
		ORDER BY r.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.RoleRow, 0)
	for rows.Next() {
		var r auth.RoleRow
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListUserBindings(userID int64) ([]auth.BindRow, error) {
	rows, err := s.DB.Query(`
		SELECT tenant_id, role_code, is_default, status
		FROM user_tenant_binding WHERE user_id = ?
		ORDER BY is_default DESC, tenant_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.BindRow, 0)
	for rows.Next() {
		var b auth.BindRow
		var def int
		if err := rows.Scan(&b.TenantID, &b.RoleCode, &def, &b.Status); err != nil {
			return nil, err
		}
		b.IsDefault = def != 0
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) CapabilityCodes(roleIDs []int64, roleCodes []string) ([]string, error) {
	seen := map[string]struct{}{}
	if len(roleIDs) > 0 {
		args := make([]any, 0, len(roleIDs))
		ph := make([]string, 0, len(roleIDs))
		for _, id := range roleIDs {
			args = append(args, id)
			ph = append(ph, "?")
		}
		q := `SELECT DISTINCT rc.capability_code
			FROM role_capability rc
			JOIN admin_role r ON r.id = rc.role_id
			WHERE r.status = 'active' AND rc.role_id IN (` + strings.Join(ph, ",") + `)`
		rows, err := s.DB.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var code string
			if err := rows.Scan(&code); err != nil {
				rows.Close()
				return nil, err
			}
			seen[code] = struct{}{}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	codes := make([]string, 0)
	for _, c := range roleCodes {
		c = strings.TrimSpace(c)
		if c != "" {
			codes = append(codes, c)
		}
	}
	if len(codes) > 0 {
		args := make([]any, 0, len(codes))
		ph := make([]string, 0, len(codes))
		for _, c := range codes {
			args = append(args, c)
			ph = append(ph, "?")
		}
		q := `SELECT DISTINCT rc.capability_code
			FROM role_capability rc
			JOIN admin_role r ON r.id = rc.role_id
			WHERE r.status = 'active' AND r.code IN (` + strings.Join(ph, ",") + `)`
		rows, err := s.DB.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var code string
			if err := rows.Scan(&code); err != nil {
				rows.Close()
				return nil, err
			}
			seen[code] = struct{}{}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	return out, nil
}

func (s *Store) CountAdminUsers() (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM admin_user`).Scan(&n)
	return n, err
}

func (s *Store) ListAdminUsers() ([]AdminUser, error) {
	rows, err := s.DB.Query(`
		SELECT id, name, password_hash, status, idp_id, idp_sub, email, created_at
		FROM admin_user ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AdminUser, 0)
	for rows.Next() {
		u, err := scanAdminUserRecord(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) ListUserRolesDetailed(userID int64) ([]AdminRole, error) {
	rows, err := s.DB.Query(`
		SELECT r.id, r.code, r.name, r.status
		FROM admin_role r
		JOIN admin_user_role ur ON ur.role_id = r.id
		WHERE ur.user_id = ?
		ORDER BY r.id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AdminRole, 0)
	for rows.Next() {
		var r AdminRole
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) ListBindingsDetailed(userID int64) ([]TenantBinding, error) {
	rows, err := s.DB.Query(`
		SELECT b.user_id, b.tenant_id, t.name, b.role_code, b.is_default, b.status, b.created_at, b.updated_at
		FROM user_tenant_binding b
		JOIN tenant t ON t.id = b.tenant_id
		WHERE b.user_id = ?
		ORDER BY b.is_default DESC, b.tenant_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantBinding, 0)
	for rows.Next() {
		var b TenantBinding
		var def int
		if err := rows.Scan(&b.UserID, &b.TenantID, &b.TenantName, &b.RoleCode, &def, &b.Status, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		b.IsDefault = def != 0
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) CreateAdminUser(name, passwordHash, status string) (int64, error) {
	var hash any
	if strings.TrimSpace(passwordHash) != "" {
		hash = passwordHash
	}
	res, err := s.DB.Exec(`INSERT INTO admin_user (name, password_hash, status) VALUES (?, ?, ?)`, name, hash, status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) CreateSSOUser(name, email, status string, idpID int64, idpSub string) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO admin_user (name, password_hash, status, idp_id, idp_sub, email)
		VALUES (?, NULL, ?, ?, ?, ?)`, name, status, idpID, idpSub, nullIfEmpty(email))
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateAdminUser(id int64, name, status, passwordHash string) error {
	var err error
	if passwordHash != "" {
		_, err = s.DB.Exec(`UPDATE admin_user SET name = ?, status = ?, password_hash = ? WHERE id = ?`, name, status, passwordHash, id)
	} else {
		_, err = s.DB.Exec(`UPDATE admin_user SET name = ?, status = ? WHERE id = ?`, name, status, id)
	}
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	_, err = s.GetAdminUserRecord(id)
	return err
}

func (s *Store) ReplaceUserRoles(userID int64, roleIDs []int64) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM admin_user_role WHERE user_id = ?`, userID); err != nil {
		return err
	}
	for _, rid := range roleIDs {
		if rid <= 0 {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, rid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ReplaceUserBindings(userID int64, binds []TenantBinding) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM user_tenant_binding WHERE user_id = ?`, userID); err != nil {
		return err
	}
	seenDefault := false
	for _, b := range binds {
		if b.TenantID <= 0 || strings.TrimSpace(b.RoleCode) == "" {
			continue
		}
		def := 0
		if b.IsDefault && !seenDefault {
			def = 1
			seenDefault = true
		}
		st := b.Status
		if st == "" {
			st = "active"
		}
		if _, err := tx.Exec(`
			INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
			VALUES (?, ?, ?, ?, ?)`, userID, b.TenantID, strings.TrimSpace(b.RoleCode), def, st); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListRoles() ([]AdminRole, error) {
	rows, err := s.DB.Query(`
		SELECT r.id, r.code, r.name, r.status,
		       (SELECT COUNT(*) FROM admin_user_role ur WHERE ur.role_id = r.id) AS user_count
		FROM admin_role r ORDER BY r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AdminRole, 0)
	for rows.Next() {
		var r AdminRole
		if err := rows.Scan(&r.ID, &r.Code, &r.Name, &r.Status, &r.UserCount); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetRole(id int64) (AdminRole, error) {
	var r AdminRole
	err := s.DB.QueryRow(`SELECT id, code, name, status FROM admin_role WHERE id = ?`, id).
		Scan(&r.ID, &r.Code, &r.Name, &r.Status)
	return r, err
}

func (s *Store) GetRoleByCode(code string) (AdminRole, error) {
	var r AdminRole
	err := s.DB.QueryRow(`SELECT id, code, name, status FROM admin_role WHERE code = ?`, code).
		Scan(&r.ID, &r.Code, &r.Name, &r.Status)
	return r, err
}

func (s *Store) GetAuthRoleByCode(code string) (auth.RoleRow, error) {
	r, err := s.GetRoleByCode(code)
	if err != nil {
		return auth.RoleRow{}, err
	}
	return auth.RoleRow{ID: r.ID, Code: r.Code, Name: r.Name, Status: r.Status}, nil
}

func (s *Store) CreateRole(code, name, status string) (int64, error) {
	res, err := s.DB.Exec(`INSERT INTO admin_role (code, name, status) VALUES (?, ?, ?)`, code, name, status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) DeleteRole(id int64) error {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM admin_user_role WHERE role_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrRoleInUse
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM role_capability WHERE role_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM admin_role WHERE id = ?`, id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	return tx.Commit()
}

func (s *Store) ListCapabilities() ([]Capability, error) {
	rows, err := s.DB.Query(`SELECT code, name, module FROM capability ORDER BY module, code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Capability, 0)
	for rows.Next() {
		var c Capability
		if err := rows.Scan(&c.Code, &c.Name, &c.Module); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListRoleCapabilityCodes(roleID int64) ([]string, error) {
	rows, err := s.DB.Query(`SELECT capability_code FROM role_capability WHERE role_id = ? ORDER BY capability_code`, roleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceRoleCapabilities(roleID int64, codes []string) error {
	allowed := map[string]struct{}{}
	caps, err := s.ListCapabilities()
	if err != nil {
		return err
	}
	for _, c := range caps {
		allowed[c.Code] = struct{}{}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM role_capability WHERE role_id = ?`, roleID); err != nil {
		return err
	}
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, ok := allowed[code]; !ok {
			return errors.New("unknown capability: " + code)
		}
		if _, err := tx.Exec(`INSERT INTO role_capability (role_id, capability_code) VALUES (?, ?)`, roleID, code); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func isDupErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "Duplicate") || strings.Contains(msg, "1062")
}
