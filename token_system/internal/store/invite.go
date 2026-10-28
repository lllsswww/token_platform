package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"token_system/internal/auth"
)

const inviteStillOpen = `consumed_at IS NULL AND declined_at IS NULL AND revoked_at IS NULL AND expire_at > UTC_TIMESTAMP(3)`
const inviteStillOpenI = `i.consumed_at IS NULL AND i.declined_at IS NULL AND i.revoked_at IS NULL AND i.expire_at > UTC_TIMESTAMP(3)`

// InviteDraft is one unused invite. UserID is set when the target already has a portal account.
type InviteDraft struct {
	TenantID int64
	Email    string
	Phone    string
	UserID   int64
	CodeHash string
	Expire   time.Time
}

// InviteRow is an open invite. The code itself is never stored or returned.
type InviteRow struct {
	ID         int64     `json:"id"`
	TenantID   int64     `json:"tenant_id"`
	TenantName string    `json:"tenant_name,omitempty"`
	Email      string    `json:"email,omitempty"`
	Phone      string    `json:"phone,omitempty"`
	UserID     int64     `json:"user_id,omitempty"`
	ExpireAt   time.Time `json:"expire_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// BindingGate decides whether an existing account can join a tenant.
// A personal binding can be released on accept. Any other active binding blocks.
func BindingGate(binds []auth.BindRow, target int64) (personal []int64, already bool, err error) {
	for _, b := range binds {
		if b.Status != "active" {
			continue
		}
		if b.TenantID == target {
			return nil, true, nil
		}
		if b.TenantKind == TenantPersonal && b.RoleCode == "individual" {
			personal = append(personal, b.TenantID)
			continue
		}
		return nil, false, ErrBindingHeld
	}
	return personal, false, nil
}

func (s *Store) InsertInvite(in InviteDraft) (int64, error) {
	var user any
	if in.UserID > 0 {
		user = in.UserID
	}
	var phone any
	if in.Phone != "" {
		phone = in.Phone
	}
	var email any
	if strings.TrimSpace(in.Email) != "" {
		email = in.Email
	}
	res, err := s.DB.Exec(`
		INSERT INTO member_invite (tenant_id, email, phone, user_id, code_hash, expire_at)
		VALUES (?, ?, ?, ?, ?, ?)`, in.TenantID, email, phone, user, in.CodeHash, in.Expire.UTC())
	if isDupErr(err) {
		return 0, ErrDuplicate
	}
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) OpenInviteExists(tenantID, userID int64, email, phone string) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM member_invite
		WHERE tenant_id = ? AND `+inviteStillOpen+`
		  AND (
		    (? > 0 AND user_id = ?)
		    OR (? <> '' AND email = ?)
		    OR (? <> '' AND phone = ?)
		  )`, tenantID, userID, userID, email, email, phone, phone).Scan(&n)
	return n > 0, err
}

func (s *Store) ListOpenInvites(tenantID int64) ([]InviteRow, error) {
	rows, err := s.DB.Query(`
		SELECT id, tenant_id, '', IFNULL(email, ''), IFNULL(phone, ''), IFNULL(user_id, 0), expire_at, created_at
		FROM member_invite
		WHERE tenant_id = ? AND `+inviteStillOpen+`
		ORDER BY id DESC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanInvites(rows)
}

func (s *Store) ListInvitesForUser(userID int64, email, phone string) ([]InviteRow, error) {
	rows, err := s.DB.Query(`
		SELECT i.id, i.tenant_id, IFNULL(t.name, ''), IFNULL(i.email, ''), IFNULL(i.phone, ''), IFNULL(i.user_id, 0), i.expire_at, i.created_at
		FROM member_invite i
		JOIN tenant t ON t.id = i.tenant_id
		WHERE `+inviteStillOpenI+`
		  AND (
		    i.user_id = ?
		    OR (i.user_id IS NULL AND ? <> '' AND i.email = ?)
		    OR (i.user_id IS NULL AND ? <> '' AND i.phone = ?)
		  )
		ORDER BY i.id DESC`, userID, email, email, phone, phone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanInvites(rows)
}

func scanInvites(rows *sql.Rows) ([]InviteRow, error) {
	out := make([]InviteRow, 0)
	for rows.Next() {
		var row InviteRow
		if err := rows.Scan(&row.ID, &row.TenantID, &row.TenantName, &row.Email, &row.Phone, &row.UserID, &row.ExpireAt, &row.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) RevokeInvite(tenantID, inviteID int64) error {
	res, err := s.DB.Exec(`
		UPDATE member_invite
		SET revoked_at = UTC_TIMESTAMP(3)
		WHERE id = ? AND tenant_id = ? AND consumed_at IS NULL AND revoked_at IS NULL`, inviteID, tenantID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrInviteExpired
	}
	return nil
}

// AcceptInvite binds an existing portal user onto the inviting tenant.
// It does not create a tenant or a wallet. A personal binding is disabled in the same transaction.
func (s *Store) AcceptInvite(userID, inviteID int64, codeHash string) (InviteRow, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return InviteRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := lockInvite(tx, inviteID, codeHash)
	if err != nil {
		return InviteRow{}, err
	}
	if err := inviteMatchesUser(tx, row, userID); err != nil {
		return InviteRow{}, err
	}
	binds, err := listBindingsTx(tx, userID)
	if err != nil {
		return InviteRow{}, err
	}
	personal, already, err := BindingGate(binds, row.TenantID)
	if err != nil {
		return InviteRow{}, err
	}
	if codes, err := roleCodesTx(tx, userID); err != nil {
		return InviteRow{}, err
	} else if portalRolesBlocked(codes) {
		return InviteRow{}, ErrBindingHeld
	}
	if !already {
		for _, id := range personal {
			if _, err := tx.Exec(`
				UPDATE user_tenant_binding SET status = 'disabled', is_default = 0
				WHERE user_id = ? AND tenant_id = ? AND status = 'active'`, userID, id); err != nil {
				return InviteRow{}, err
			}
		}
		if _, err := tx.Exec(`UPDATE user_tenant_binding SET is_default = 0 WHERE user_id = ?`, userID); err != nil {
			return InviteRow{}, err
		}
		if _, err := tx.Exec(`
			INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
			VALUES (?, ?, 'tenant_user', 1, 'active')
			ON DUPLICATE KEY UPDATE role_code = 'tenant_user', is_default = 1, status = 'active'`, userID, row.TenantID); err != nil {
			return InviteRow{}, err
		}
		if _, err := tx.Exec(`
			DELETE ur FROM admin_user_role ur
			JOIN admin_role r ON r.id = ur.role_id
			WHERE ur.user_id = ? AND r.code = 'individual'`, userID); err != nil {
			return InviteRow{}, err
		}
		res, err := tx.Exec(`
			INSERT IGNORE INTO admin_user_role (user_id, role_id)
			SELECT ?, id FROM admin_role WHERE code = 'tenant_user' AND status = 'active'`, userID)
		if err != nil {
			return InviteRow{}, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var has int
			if err := tx.QueryRow(`
				SELECT COUNT(*) FROM admin_user_role ur
				JOIN admin_role r ON r.id = ur.role_id
				WHERE ur.user_id = ? AND r.code = 'tenant_user'`, userID).Scan(&has); err != nil {
				return InviteRow{}, err
			}
			if has == 0 {
				return InviteRow{}, ErrPortalRole
			}
		}
	}
	res, err := tx.Exec(`
		UPDATE member_invite SET consumed_at = UTC_TIMESTAMP(3)
		WHERE id = ? AND `+inviteStillOpen, row.ID)
	if err != nil {
		return InviteRow{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return InviteRow{}, inviteClosed(tx, row.ID)
	}
	if err := tx.Commit(); err != nil {
		return InviteRow{}, err
	}
	return row, nil
}

// DeclineInvite records a no. A later yes cannot overwrite it, and a second no returns the stored state.
func (s *Store) DeclineInvite(userID, inviteID int64, codeHash string) (InviteRow, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return InviteRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := lockInvite(tx, inviteID, codeHash)
	if err != nil {
		return InviteRow{}, err
	}
	if err := inviteMatchesUser(tx, row, userID); err != nil {
		return InviteRow{}, err
	}
	res, err := tx.Exec(`
		UPDATE member_invite SET declined_at = UTC_TIMESTAMP(3)
		WHERE id = ? AND `+inviteStillOpen, row.ID)
	if err != nil {
		return InviteRow{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return InviteRow{}, inviteClosed(tx, row.ID)
	}
	if err := tx.Commit(); err != nil {
		return InviteRow{}, err
	}
	return row, nil
}

func lockInvite(tx *sql.Tx, inviteID int64, codeHash string) (InviteRow, error) {
	q := `
		SELECT i.id, i.tenant_id, IFNULL(t.name, ''), IFNULL(i.email, ''), IFNULL(i.phone, ''), IFNULL(i.user_id, 0), i.expire_at, i.created_at,
		       i.consumed_at, i.declined_at, i.revoked_at
		FROM member_invite i
		JOIN tenant t ON t.id = i.tenant_id
		WHERE `
	var arg any
	if inviteID > 0 {
		q += `i.id = ?`
		arg = inviteID
	} else {
		q += `i.code_hash = ?`
		arg = codeHash
	}
	q += ` FOR UPDATE`
	var row InviteRow
	var consumed, declined, revoked sql.NullTime
	err := tx.QueryRow(q, arg).Scan(
		&row.ID, &row.TenantID, &row.TenantName, &row.Email, &row.Phone, &row.UserID, &row.ExpireAt, &row.CreatedAt,
		&consumed, &declined, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return InviteRow{}, ErrInviteExpired
	}
	if err != nil {
		return InviteRow{}, err
	}
	if err := inviteClosedError(consumed, declined, revoked, row.ExpireAt); err != nil {
		return InviteRow{}, err
	}
	return row, nil
}

func inviteClosed(tx *sql.Tx, id int64) error {
	var consumed, declined, revoked sql.NullTime
	var expire time.Time
	err := tx.QueryRow(`
		SELECT consumed_at, declined_at, revoked_at, expire_at FROM member_invite WHERE id = ?`, id).
		Scan(&consumed, &declined, &revoked, &expire)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInviteExpired
	}
	if err != nil {
		return err
	}
	if err := inviteClosedError(consumed, declined, revoked, expire); err != nil {
		return err
	}
	return ErrInviteUsed
}

func inviteClosedError(consumed, declined, revoked sql.NullTime, expire time.Time) error {
	if consumed.Valid {
		return ErrInviteUsed
	}
	if declined.Valid {
		return ErrInviteDeclined
	}
	if revoked.Valid {
		return ErrInviteRevoked
	}
	if !expire.After(time.Now()) {
		return ErrInviteExpired
	}
	return nil
}

func inviteMatchesUser(tx *sql.Tx, row InviteRow, userID int64) error {
	var email, phone sql.NullString
	err := tx.QueryRow(`SELECT email, phone FROM admin_user WHERE id = ?`, userID).Scan(&email, &phone)
	if err != nil {
		return err
	}
	if row.UserID > 0 && row.UserID != userID {
		return ErrInviteNotYours
	}
	if row.UserID == userID {
		return nil
	}
	userEmail := ""
	if email.Valid {
		userEmail = email.String
	}
	userPhone := ""
	if phone.Valid {
		userPhone = phone.String
	}
	if row.Email != "" && userEmail != "" && row.Email == userEmail {
		return nil
	}
	if row.Phone != "" && userPhone != "" && row.Phone == userPhone {
		return nil
	}
	return ErrInviteNotYours
}

func listBindingsTx(tx *sql.Tx, userID int64) ([]auth.BindRow, error) {
	rows, err := tx.Query(`
		SELECT b.tenant_id, b.role_code, b.status, IFNULL(t.kind, 'enterprise')
		FROM user_tenant_binding b
		JOIN tenant t ON t.id = b.tenant_id
		WHERE b.user_id = ? FOR UPDATE`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]auth.BindRow, 0)
	for rows.Next() {
		var b auth.BindRow
		if err := rows.Scan(&b.TenantID, &b.RoleCode, &b.Status, &b.TenantKind); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func roleCodesTx(tx *sql.Tx, userID int64) ([]string, error) {
	rows, err := tx.Query(`
		SELECT r.code FROM admin_user_role ur
		JOIN admin_role r ON r.id = ur.role_id
		WHERE ur.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out = append(out, code)
	}
	return out, rows.Err()
}

func portalRolesBlocked(codes []string) bool {
	for _, code := range codes {
		if code != "" && !auth.IsPortalRole(code) {
			return true
		}
	}
	return false
}
