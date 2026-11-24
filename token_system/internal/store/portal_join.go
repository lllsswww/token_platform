package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

type IndividualRegister struct {
	DisplayName  string
	Email        string
	PasswordHash string
	BodyHash     string
}

type MemberJoin struct {
	Email        string
	PasswordHash string
	InviteCode   string
	InviteHash   string
	BodyHash     string
}

type MemberJoined struct {
	UserID   int64
	TenantID int64
	Pending  bool
	Replay   bool
}

func (s *Store) RegisterIndividual(in IndividualRegister) (CustomerRegistered, error) {
	name := strings.TrimSpace(in.DisplayName)
	if name == "" || len(name) > 128 {
		return CustomerRegistered{}, ErrDisplayName
	}
	if hit, err := s.emailOnVerifiedDomain(in.Email); err != nil {
		return CustomerRegistered{}, err
	} else if hit {
		return CustomerRegistered{}, ErrEnterpriseEmail
	}
	out, err := s.registerIndividualTx(in, name)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, ErrEmailTaken) && !isDupErr(err) {
		return CustomerRegistered{}, err
	}
	replay, ok, rerr := s.replayCustomer(CustomerRegister{Email: in.Email, BodyHash: in.BodyHash})
	if rerr != nil {
		return CustomerRegistered{}, rerr
	}
	if ok {
		return replay, nil
	}
	return CustomerRegistered{}, ErrEmailTaken
}

func (s *Store) registerIndividualTx(in IndividualRegister, displayName string) (CustomerRegistered, error) {
	if hash, _, ok, err := s.getIdem(in.Email, IdemRegister); err != nil {
		return CustomerRegistered{}, err
	} else if ok {
		if hash != in.BodyHash {
			return CustomerRegistered{}, ErrEmailTaken
		}
		loaded, err := s.loadCustomerByEmail(in.Email)
		if err != nil {
			return CustomerRegistered{}, err
		}
		loaded.Replay = true
		return loaded, nil
	}
	if _, err := s.GetAdminUserByEmail(in.Email); err == nil {
		return CustomerRegistered{}, ErrEmailTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return CustomerRegistered{}, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return CustomerRegistered{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var roleID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = 'individual' AND status = 'active'`).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CustomerRegistered{}, ErrPortalRole
		}
		return CustomerRegistered{}, err
	}
	res, err := tx.Exec(`
		INSERT INTO tenant (name, status, billing_cycle, metering_window, settlement_currency, billing_mode, kind, kyc_status)
		VALUES (?, 'active', 'monthly', 'hourly', 'CNY', 'prepaid', 'personal', 'none')`, displayName)
	if err != nil {
		return CustomerRegistered{}, err
	}
	tenantID, err := res.LastInsertId()
	if err != nil {
		return CustomerRegistered{}, err
	}
	res, err = tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status, display_name)
		VALUES (?, ?, 'active', ?, 'unverified', ?)`, in.Email, in.PasswordHash, in.Email, displayName)
	if err != nil {
		if isDupErr(err) {
			return CustomerRegistered{}, ErrEmailTaken
		}
		return CustomerRegistered{}, err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, roleID); err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, 'individual', 1, 'active')`, userID, tenantID); err != nil {
		return CustomerRegistered{}, err
	}
	if err := insertAccountTx(tx, tenantID, "CNY", false); err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO idempotency_record (idem_key, idem_type, biz_status, request_body_hash, resource_no)
		VALUES (?, ?, 'created', ?, ?)`, in.Email, IdemRegister, in.BodyHash, strconv.FormatInt(userID, 10)); err != nil {
		if isDupErr(err) {
			return CustomerRegistered{}, ErrEmailTaken
		}
		return CustomerRegistered{}, err
	}
	if err := tx.Commit(); err != nil {
		return CustomerRegistered{}, err
	}
	return CustomerRegistered{UserID: userID, TenantID: tenantID}, nil
}

func (s *Store) JoinMember(in MemberJoin) (MemberJoined, error) {
	if strings.TrimSpace(in.InviteHash) != "" {
		return s.joinByInvite(in)
	}
	return s.joinByDomain(in)
}

func (s *Store) joinByInvite(in MemberJoin) (MemberJoined, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return MemberJoined{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var id, tenantID int64
	var email string
	var expire time.Time
	var consumed sql.NullTime
	var targetUser int64
	var revoked, declined sql.NullTime
	err = tx.QueryRow(`
		SELECT id, tenant_id, IFNULL(email, ''), IFNULL(user_id, 0), expire_at, consumed_at, declined_at, revoked_at
		FROM member_invite WHERE code_hash = ? FOR UPDATE`, in.InviteHash).Scan(&id, &tenantID, &email, &targetUser, &expire, &consumed, &declined, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return MemberJoined{}, ErrInviteExpired
	}
	if err != nil {
		return MemberJoined{}, err
	}
	if err := inviteClosedError(consumed, declined, revoked, expire); err != nil {
		return MemberJoined{}, err
	}
	if targetUser > 0 {
		return MemberJoined{}, ErrInviteNeedsLogin
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if in.Email != "" && in.Email != email {
		return MemberJoined{}, ErrInviteExpired
	}
	userID, pending, err := s.insertPortalUser(tx, email, in.PasswordHash, tenantID, "tenant_user", "active")
	if err != nil {
		return MemberJoined{}, err
	}
	res, err := tx.Exec(`
		UPDATE member_invite SET consumed_at = CURRENT_TIMESTAMP(3)
		WHERE id = ? AND `+inviteStillOpen, id)
	if err != nil {
		return MemberJoined{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return MemberJoined{}, inviteClosed(tx, id)
	}
	if err := tx.Commit(); err != nil {
		return MemberJoined{}, err
	}
	return MemberJoined{UserID: userID, TenantID: tenantID, Pending: pending}, nil
}

func (s *Store) joinByDomain(in MemberJoin) (MemberJoined, error) {
	domain := emailDomain(in.Email)
	if domain == "" {
		return MemberJoined{}, ErrDomainUnverified
	}
	var tenantID int64
	var status string
	err := s.DB.QueryRow(`
		SELECT tenant_id, status FROM tenant_email_domain WHERE domain = ?`, domain).Scan(&tenantID, &status)
	if errors.Is(err, sql.ErrNoRows) || status != "verified" {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return MemberJoined{}, err
		}
		return MemberJoined{}, ErrDomainUnverified
	}
	if err != nil {
		return MemberJoined{}, err
	}
	if hash, _, ok, err := s.getIdem(in.Email, IdemMemberJoin); err != nil {
		return MemberJoined{}, err
	} else if ok && hash == in.BodyHash {
		u, err := s.GetAdminUserByEmail(in.Email)
		if err != nil {
			return MemberJoined{}, err
		}
		return MemberJoined{UserID: u.ID, TenantID: tenantID, Pending: true, Replay: true}, nil
	} else if ok {
		return MemberJoined{}, ErrEmailTaken
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return MemberJoined{}, err
	}
	defer func() { _ = tx.Rollback() }()
	userID, _, err := s.insertPortalUser(tx, in.Email, in.PasswordHash, tenantID, "tenant_user", "pending")
	if err != nil {
		return MemberJoined{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO idempotency_record (idem_key, idem_type, biz_status, request_body_hash, resource_no)
		VALUES (?, ?, 'pending', ?, ?)`, in.Email, IdemMemberJoin, in.BodyHash, strconv.FormatInt(userID, 10)); err != nil {
		if isDupErr(err) {
			return MemberJoined{}, ErrEmailTaken
		}
		return MemberJoined{}, err
	}
	if err := tx.Commit(); err != nil {
		return MemberJoined{}, err
	}
	return MemberJoined{UserID: userID, TenantID: tenantID, Pending: true}, nil
}

func (s *Store) insertPortalUser(tx *sql.Tx, email, passwordHash string, tenantID int64, roleCode, bindStatus string) (int64, bool, error) {
	var roleID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = ? AND status = 'active'`, roleCode).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, ErrPortalRole
		}
		return 0, false, err
	}
	if _, err := s.GetAdminUserByEmail(email); err == nil {
		return 0, false, ErrEmailTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status)
		VALUES (?, ?, 'active', ?, 'unverified')`, email, passwordHash, email)
	if err != nil {
		if isDupErr(err) {
			return 0, false, ErrEmailTaken
		}
		return 0, false, err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, roleID); err != nil {
		return 0, false, err
	}
	if _, err := tx.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, ?, 1, ?)`, userID, tenantID, roleCode, bindStatus); err != nil {
		return 0, false, err
	}
	return userID, bindStatus != "active", nil
}

func (s *Store) emailOnVerifiedDomain(email string) (bool, error) {
	domain := emailDomain(email)
	if domain == "" {
		return false, nil
	}
	var status string
	err := s.DB.QueryRow(`SELECT status FROM tenant_email_domain WHERE domain = ?`, domain).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return status == "verified", nil
}

func emailDomain(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return ""
	}
	return email[at+1:]
}
