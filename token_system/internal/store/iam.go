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
var ErrMixedIdentity = errors.New("mixed identity")

type AdminUser struct {
	ID                 int64     `json:"id"`
	Name               string    `json:"name"`
	PasswordHash       string    `json:"-"`
	Status             string    `json:"status"`
	IdPID              *int64    `json:"idp_id,omitempty"`
	IdPSub             string    `json:"idp_sub,omitempty"`
	Email              string    `json:"email,omitempty"`
	EmailStatus        string    `json:"email_status,omitempty"`
	Phone              string    `json:"phone,omitempty"`
	DisplayName        string    `json:"display_name,omitempty"`
	SigningEntity      string    `json:"-"`
	MustChangePassword bool      `json:"-"`
	CreatedAt          time.Time `json:"created_at"`
}

const adminUserCols = `id, name, password_hash, status, idp_id, idp_sub, email, IFNULL(email_status, 'verified'), IFNULL(signing_entity, ''), IFNULL(phone, ''), IFNULL(display_name, ''), IFNULL(must_change_password, 0)`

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
	var hash, email, sub, phone sql.NullString
	var idpID sql.NullInt64
	var must int
	err := scanner.Scan(&u.ID, &u.Name, &hash, &u.Status, &idpID, &sub, &email, &u.EmailStatus, &u.SigningEntity, &phone, &u.DisplayName, &must)
	if err != nil {
		return auth.UserRow{}, err
	}
	u.PasswordHash = hash.String
	u.Email = email.String
	u.Phone = phone.String
	u.IdPSub = sub.String
	if idpID.Valid {
		v := idpID.Int64
		u.IdPID = &v
	}
	u.MustChangePassword = must == 1
	return u, nil
}

func scanAdminUserRecord(scanner interface {
	Scan(dest ...any) error
}) (AdminUser, error) {
	var u AdminUser
	var hash, email, sub, phone sql.NullString
	var idpID sql.NullInt64
	var must int
	err := scanner.Scan(&u.ID, &u.Name, &hash, &u.Status, &idpID, &sub, &email, &u.EmailStatus, &u.SigningEntity, &phone, &u.DisplayName, &must, &u.CreatedAt)
	if err != nil {
		return AdminUser{}, err
	}
	u.PasswordHash = hash.String
	u.Email = email.String
	u.Phone = phone.String
	u.IdPSub = sub.String
	if idpID.Valid {
		v := idpID.Int64
		u.IdPID = &v
	}
	u.MustChangePassword = must == 1
	return u, nil
}

func (s *Store) GetAdminUserByName(name string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+` FROM admin_user WHERE name = ?`, name)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserByEmail(email string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+` FROM admin_user WHERE email = ?`, email)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserByPhone(phone string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+` FROM admin_user WHERE phone = ?`, phone)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUser(id int64) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+` FROM admin_user WHERE id = ?`, id)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserByIdP(idpID int64, sub string) (auth.UserRow, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+`
		FROM admin_user WHERE idp_id = ? AND idp_sub = ?`, idpID, sub)
	return scanAdminUserRow(row)
}

func (s *Store) GetAdminUserRecord(id int64) (AdminUser, error) {
	row := s.DB.QueryRow(`
		SELECT `+adminUserCols+`, created_at FROM admin_user WHERE id = ?`, id)
	return scanAdminUserRecord(row)
}

// SetPassword replaces the local password and clears or keeps the first-login flag.
func (s *Store) SetPassword(userID int64, passwordHash string, mustChange bool) error {
	flag := 0
	if mustChange {
		flag = 1
	}
	res, err := s.DB.Exec(`
		UPDATE admin_user SET password_hash = ?, must_change_password = ? WHERE id = ? AND status = 'active'`,
		passwordHash, flag, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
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
		SELECT b.tenant_id, b.role_code, b.is_default, b.status, IFNULL(t.kind, 'enterprise'), IFNULL(t.name, '')
		FROM user_tenant_binding b
		JOIN tenant t ON t.id = b.tenant_id
		WHERE b.user_id = ?
		ORDER BY b.is_default DESC, b.tenant_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.BindRow, 0)
	for rows.Next() {
		var b auth.BindRow
		var def int
		if err := rows.Scan(&b.TenantID, &b.RoleCode, &def, &b.Status, &b.TenantKind, &b.TenantName); err != nil {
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
		SELECT ` + adminUserCols + `, created_at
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
	return s.CreateAdminUserMust(name, passwordHash, status, false)
}

// CreateAdminUserMust creates the account with the first-login flag already set, in one
// statement, so there is no moment where an operator-set password is usable as is.
func (s *Store) CreateAdminUserMust(name, passwordHash, status string, forceChange bool) (int64, error) {
	var hash any
	if strings.TrimSpace(passwordHash) != "" {
		hash = passwordHash
	}
	flag := 0
	if forceChange {
		flag = 1
	}
	res, err := s.DB.Exec(`INSERT INTO admin_user (name, password_hash, status, must_change_password) VALUES (?, ?, ?, ?)`, name, hash, status, flag)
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
		INSERT INTO admin_user (name, password_hash, status, idp_id, idp_sub, email, email_status)
		VALUES (?, NULL, ?, ?, ?, ?, 'verified')`, name, status, idpID, idpSub, nullIfEmpty(email))
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateAdminUser(id int64, name, status, passwordHash string) error {
	return s.UpdateAdminUserMust(id, name, status, passwordHash, false)
}

// UpdateAdminUserMust is UpdateAdminUser, and with forceChange it sets the first-login
// flag together with the new password. Without forceChange the flag is left alone.
func (s *Store) UpdateAdminUserMust(id int64, name, status, passwordHash string, forceChange bool) error {
	var err error
	if passwordHash != "" && forceChange {
		_, err = s.DB.Exec(`UPDATE admin_user SET name = ?, status = ?, password_hash = ?, must_change_password = 1 WHERE id = ?`, name, status, passwordHash, id)
	} else if passwordHash != "" {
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

func isPlatformRoleCode(code string) bool {
	code = strings.TrimSpace(code)
	if code == "" {
		return false
	}
	return !auth.IsPortalRole(code)
}

func bindingCounts(b TenantBinding) bool {
	if b.TenantID <= 0 || strings.TrimSpace(b.RoleCode) == "" {
		return false
	}
	st := b.Status
	if st == "" {
		st = "active"
	}
	return st == "active"
}

func userSurfaceMixed(roleCodes []string, binds []TenantBinding) bool {
	active := 0
	portal := ""
	for _, b := range binds {
		if !bindingCounts(b) {
			continue
		}
		active++
		if isPlatformRoleCode(b.RoleCode) {
			return true
		}
		if auth.IsPortalRole(b.RoleCode) {
			code := strings.TrimSpace(b.RoleCode)
			if portal != "" && portal != code {
				return true
			}
			portal = code
		}
	}
	if active > 1 {
		return true
	}
	if active == 0 {
		return false
	}
	for _, code := range roleCodes {
		if isPlatformRoleCode(code) {
			return true
		}
		if auth.IsPortalRole(code) && portal != "" && strings.TrimSpace(code) != portal {
			return true
		}
	}
	return false
}

func (s *Store) roleCodesByIDs(roleIDs []int64) ([]string, error) {
	out := make([]string, 0, len(roleIDs))
	for _, id := range roleIDs {
		if id <= 0 {
			continue
		}
		role, err := s.GetRole(id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			return nil, err
		}
		out = append(out, role.Code)
	}
	return out, nil
}

func (s *Store) GuardUserSurface(roleIDs []int64, binds []TenantBinding) error {
	codes, err := s.roleCodesByIDs(roleIDs)
	if err != nil {
		return err
	}
	if userSurfaceMixed(codes, binds) {
		return ErrMixedIdentity
	}
	return nil
}

func (s *Store) ListMixedUsers() ([]AdminUser, error) {
	rows, err := s.DB.Query(`
		SELECT DISTINCT u.id, u.name
		FROM admin_user u
		JOIN user_tenant_binding b ON b.user_id = u.id AND b.status = 'active'
		WHERE (b.role_code <> '' AND b.role_code NOT IN ('tenant_admin', 'tenant_user', 'individual'))
		   OR EXISTS (
				SELECT 1 FROM admin_user_role ur
				JOIN admin_role r ON r.id = ur.role_id
				WHERE ur.user_id = u.id
				  AND r.code NOT IN ('tenant_admin', 'tenant_user', 'individual')
		   )
		ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AdminUser, 0)
	for rows.Next() {
		var u AdminUser
		if err := rows.Scan(&u.ID, &u.Name); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) ReplaceUserRoles(userID int64, roleIDs []int64) error {
	codes, err := s.roleCodesByIDs(roleIDs)
	if err != nil {
		return err
	}
	current, err := s.ListUserBindings(userID)
	if err != nil {
		return err
	}
	binds := make([]TenantBinding, 0, len(current))
	for _, b := range current {
		binds = append(binds, TenantBinding{TenantID: b.TenantID, RoleCode: b.RoleCode, IsDefault: b.IsDefault, Status: b.Status})
	}
	if userSurfaceMixed(codes, binds) {
		return ErrMixedIdentity
	}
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
	roles, err := s.ListUserRolesDetailed(userID)
	if err != nil {
		return err
	}
	codes := make([]string, 0, len(roles))
	for _, r := range roles {
		codes = append(codes, r.Code)
	}
	if userSurfaceMixed(codes, binds) {
		return ErrMixedIdentity
	}
	if err := s.guardBindingKinds(userID, binds); err != nil {
		return err
	}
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

func (s *Store) guardBindingKinds(userID int64, binds []TenantBinding) error {
	for _, b := range binds {
		if !bindingCounts(b) {
			continue
		}
		t, err := s.GetTenant(b.TenantID)
		if err != nil {
			return err
		}
		kind := t.Kind
		if kind == "" {
			kind = TenantEnterprise
		}
		code := strings.TrimSpace(b.RoleCode)
		switch code {
		case "tenant_admin":
			if kind != TenantEnterprise {
				return ErrMixedIdentity
			}
		case "tenant_user":
			if kind != TenantEnterprise {
				return ErrMixedIdentity
			}
			var n int
			if err := s.DB.QueryRow(`
				SELECT COUNT(*) FROM user_tenant_binding
				WHERE tenant_id = ? AND role_code = 'tenant_admin' AND status = 'active' AND user_id <> ?`,
				b.TenantID, userID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return ErrMixedIdentity
			}
		case "individual":
			if kind != TenantPersonal {
				return ErrMixedIdentity
			}
			var n int
			if err := s.DB.QueryRow(`
				SELECT COUNT(*) FROM user_tenant_binding
				WHERE tenant_id = ? AND status = 'active' AND user_id <> ?`,
				b.TenantID, userID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return ErrMixedIdentity
			}
		}
	}
	return nil
}

func (s *Store) BindPortalMember(userID, tenantID int64, roleCode, status string) error {
	roleCode = strings.TrimSpace(roleCode)
	if status == "" {
		status = "active"
	}
	if !auth.IsPortalRole(roleCode) {
		return ErrMixedIdentity
	}
	if status == "active" {
		var n int
		if err := s.DB.QueryRow(`
			SELECT COUNT(*) FROM user_tenant_binding
			WHERE user_id = ? AND status = 'active' AND tenant_id <> ?`, userID, tenantID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrMixedIdentity
		}
	}
	if err := s.guardBindingKinds(userID, []TenantBinding{{
		TenantID: tenantID, RoleCode: roleCode, Status: status, IsDefault: true,
	}}); err != nil {
		return err
	}
	_, err := s.DB.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, ?, 1, ?)
		ON DUPLICATE KEY UPDATE role_code = VALUES(role_code), status = VALUES(status), is_default = 1`,
		userID, tenantID, roleCode, status)
	return err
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
