package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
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
	if _, err := tx.Exec(`UPDATE admin_user SET email_status = 'verified' WHERE id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE email_verify_token SET consumed_at = CURRENT_TIMESTAMP(3) WHERE token_hash = ?`, tokenHash); err != nil {
		return err
	}
	return tx.Commit()
}
