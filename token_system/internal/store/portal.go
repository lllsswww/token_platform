package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

const IdemRegister = "register"
const IdemMemberJoin = "member_join"

var ErrEmailTaken = errors.New("email taken")
var ErrPortalRole = errors.New("tenant admin role missing")
var ErrVerifyToken = errors.New("verify token invalid")
var ErrEnterpriseEmail = errors.New("enterprise email")
var ErrInviteExpired = errors.New("invite expired")
var ErrInviteUsed = errors.New("invite used")
var ErrInviteRevoked = errors.New("invite revoked")
var ErrInviteNeedsLogin = errors.New("invite needs login")
var ErrInviteNotYours = errors.New("invite not yours")
var ErrInviteDeclined = errors.New("invite declined")
var ErrSubAccountDeleteDenied = errors.New("sub account delete denied")
var ErrBindingHeld = errors.New("binding held")
var ErrAlreadyMember = errors.New("already member")
var ErrInviteTargetMissing = errors.New("invite target missing")
var ErrDomainUnverified = errors.New("domain unverified")
var ErrDomainConflict = errors.New("domain conflict")
var ErrDisplayName = errors.New("display name required")

type CustomerRegister struct {
	TenantName   string
	Email        string
	PasswordHash string
	BodyHash     string
}

type CustomerRegistered struct {
	UserID   int64
	TenantID int64
	Replay   bool
}

func RegisterBodyHash(tenantName, email, password string) string {
	sum := sha256.Sum256([]byte(tenantName + "\n" + email + "\n" + password))
	return hex.EncodeToString(sum[:])
}

func (s *Store) RegisterCustomer(in CustomerRegister) (CustomerRegistered, error) {
	out, err := s.registerCustomerTx(in)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, ErrEmailTaken) && !isDupErr(err) {
		return CustomerRegistered{}, err
	}
	replay, ok, rerr := s.replayCustomer(in)
	if rerr != nil {
		return CustomerRegistered{}, rerr
	}
	if ok {
		return replay, nil
	}
	return CustomerRegistered{}, ErrEmailTaken
}

func (s *Store) replayCustomer(in CustomerRegister) (CustomerRegistered, bool, error) {
	hash, resource, ok, err := s.getIdem(in.Email, IdemRegister)
	if err != nil || !ok || hash != in.BodyHash || resource == "" {
		return CustomerRegistered{}, false, err
	}
	loaded, err := s.loadCustomerByEmail(in.Email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CustomerRegistered{}, false, nil
		}
		return CustomerRegistered{}, false, err
	}
	loaded.Replay = true
	return loaded, true, nil
}

func (s *Store) registerCustomerTx(in CustomerRegister) (CustomerRegistered, error) {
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
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = 'tenant_admin' AND status = 'active'`).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CustomerRegistered{}, ErrPortalRole
		}
		return CustomerRegistered{}, err
	}
	res, err := tx.Exec(`
		INSERT INTO tenant (name, status, billing_cycle, metering_window, settlement_currency, billing_mode, kind, kyc_status)
		VALUES (?, 'active', 'monthly', 'hourly', 'CNY', 'prepaid', 'enterprise', 'none')`, in.TenantName)
	if err != nil {
		return CustomerRegistered{}, err
	}
	tenantID, err := res.LastInsertId()
	if err != nil {
		return CustomerRegistered{}, err
	}
	res, err = tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status)
		VALUES (?, ?, 'active', ?, 'unverified')`, in.Email, in.PasswordHash, in.Email)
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
		VALUES (?, ?, 'tenant_admin', 1, 'active')`, userID, tenantID); err != nil {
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

func (s *Store) loadCustomerByEmail(email string) (CustomerRegistered, error) {
	u, err := s.GetAdminUserByEmail(email)
	if err != nil {
		return CustomerRegistered{}, err
	}
	binds, err := s.ListUserBindings(u.ID)
	if err != nil {
		return CustomerRegistered{}, err
	}
	var tenantID int64
	for _, b := range binds {
		if b.Status != "active" {
			continue
		}
		tenantID = b.TenantID
		if b.IsDefault {
			break
		}
	}
	if tenantID <= 0 {
		return CustomerRegistered{}, sql.ErrNoRows
	}
	return CustomerRegistered{UserID: u.ID, TenantID: tenantID}, nil
}

func (s *Store) getIdem(key, typ string) (hash, resource string, ok bool, err error) {
	var h, res sql.NullString
	err = s.DB.QueryRow(`
		SELECT request_body_hash, resource_no
		FROM idempotency_record WHERE idem_key = ? AND idem_type = ?`, key, typ).Scan(&h, &res)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return h.String, res.String, true, nil
}

func (s *Store) SaveEmailVerify(userID int64, tokenHash string, expire time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		UPDATE email_verify_token SET consumed_at = CURRENT_TIMESTAMP(3)
		WHERE user_id = ? AND consumed_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		INSERT INTO email_verify_token (user_id, token_hash, expire_at)
		VALUES (?, ?, ?)`, userID, tokenHash, expire); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ConsumeEmailVerify(tokenHash string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var userID int64
	var expire time.Time
	var consumed sql.NullTime
	err = tx.QueryRow(`
		SELECT user_id, expire_at, consumed_at FROM email_verify_token WHERE token_hash = ? FOR UPDATE`, tokenHash).
		Scan(&userID, &expire, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrVerifyToken
	}
	if err != nil {
		return err
	}
	if consumed.Valid || !expire.After(time.Now()) {
		return ErrVerifyToken
	}
	var pending sql.NullString
	if err := tx.QueryRow(`SELECT pending_email FROM admin_user WHERE id = ? FOR UPDATE`, userID).Scan(&pending); err != nil {
		return err
	}
	if pending.Valid && strings.TrimSpace(pending.String) != "" {
		next := strings.TrimSpace(pending.String)
		var other int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE id <> ? AND email = ?`, userID, next).Scan(&other); err != nil {
			return err
		}
		if other > 0 {
			return ErrEmailTaken
		}
		if _, err := tx.Exec(`UPDATE admin_user SET email = ?, email_status = 'verified', pending_email = NULL WHERE id = ?`, next, userID); err != nil {
			if isDupErr(err) {
				return ErrEmailTaken
			}
			return err
		}
	} else if _, err := tx.Exec(`UPDATE admin_user SET email_status = 'verified', pending_email = NULL WHERE id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE email_verify_token SET consumed_at = CURRENT_TIMESTAMP(3) WHERE token_hash = ?`, tokenHash); err != nil {
		return err
	}
	return tx.Commit()
}

// StageEnterpriseEmail keeps a verified address until the new code is consumed.
// A first bind, or a bind that is still unverified, writes the address immediately.
func (s *Store) StageEnterpriseEmail(userID int64, email string) (pending bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var current, status string
	if err := tx.QueryRow(`
		SELECT IFNULL(email, ''), IFNULL(email_status, '') FROM admin_user WHERE id = ? FOR UPDATE`, userID).
		Scan(&current, &status); err != nil {
		return false, err
	}
	var other int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM admin_user WHERE id <> ? AND (email = ? OR pending_email = ?)`, userID, email, email).Scan(&other); err != nil {
		return false, err
	}
	if other > 0 {
		return false, ErrEmailTaken
	}
	if status == "verified" && strings.TrimSpace(current) != "" {
		if _, err := tx.Exec(`UPDATE admin_user SET pending_email = ? WHERE id = ?`, email, userID); err != nil {
			return false, err
		}
		if err := tx.Commit(); err != nil {
			return false, err
		}
		return true, nil
	}
	if _, err := tx.Exec(`
		UPDATE admin_user SET email = ?, email_status = 'unverified', pending_email = NULL WHERE id = ?`, email, userID); err != nil {
		if isDupErr(err) {
			return false, ErrEmailTaken
		}
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) TenantOwnsVerifiedDomain(tenantID int64, email string) (bool, error) {
	at := strings.LastIndex(email, "@")
	if at < 0 || at == len(email)-1 {
		return false, nil
	}
	domain := email[at+1:]
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM tenant_email_domain
		WHERE tenant_id = ? AND domain = ? AND status = 'verified'`, tenantID, domain).Scan(&n)
	return n > 0, err
}
