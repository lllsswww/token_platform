package store

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

var ErrPhoneTaken = errors.New("phone taken")
var ErrPhoneKind = errors.New("invalid phone account kind")
var ErrPhoneCode = errors.New("phone code invalid")
var ErrPhoneCodeExpired = errors.New("phone code expired")
var ErrPhoneCodeLimited = errors.New("phone code limited")

type PhoneRegister struct {
	Kind         string
	Phone        string
	DisplayName  string
	PasswordHash string
	BodyHash     string
}

// PhoneAccountBinding is the control-plane role created by phone registration.
// A phone account is always an individual. Enterprise admin is granted after review.
func PhoneAccountBinding(kind string) (tenantKind, role string, err error) {
	switch strings.TrimSpace(kind) {
	case "personal":
		return "personal", "individual", nil
	default:
		return "", "", ErrPhoneKind
	}
}

func (s *Store) RegisterPhoneCustomer(in PhoneRegister) (CustomerRegistered, error) {
	tenantKind, role, err := PhoneAccountBinding(in.Kind)
	if err != nil {
		return CustomerRegistered{}, err
	}
	phone := strings.TrimSpace(in.Phone)
	if phone == "" || in.PasswordHash == "" || in.BodyHash == "" {
		return CustomerRegistered{}, ErrPhoneKind
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" || len(name) > 128 {
		name = phone
	}
	out, err := s.registerPhoneTx(in, phone, name, tenantKind, role)
	if err == nil {
		return out, nil
	}
	if !errors.Is(err, ErrPhoneTaken) && !isDupErr(err) {
		return CustomerRegistered{}, err
	}
	replay, ok, rerr := s.replayPhone(in)
	if rerr != nil {
		return CustomerRegistered{}, rerr
	}
	if ok {
		return replay, nil
	}
	return CustomerRegistered{}, ErrPhoneTaken
}

func (s *Store) replayPhone(in PhoneRegister) (CustomerRegistered, bool, error) {
	hash, resource, ok, err := s.getIdem(in.Phone, IdemRegister)
	if err != nil || !ok || hash != in.BodyHash || resource == "" {
		return CustomerRegistered{}, false, err
	}
	loaded, err := s.loadCustomerByPhone(in.Phone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CustomerRegistered{}, false, nil
		}
		return CustomerRegistered{}, false, err
	}
	loaded.Replay = true
	return loaded, true, nil
}

func (s *Store) registerPhoneTx(in PhoneRegister, phone, displayName, tenantKind, role string) (CustomerRegistered, error) {
	if hash, _, ok, err := s.getIdem(phone, IdemRegister); err != nil {
		return CustomerRegistered{}, err
	} else if ok {
		if hash != in.BodyHash {
			return CustomerRegistered{}, ErrPhoneTaken
		}
		loaded, err := s.loadCustomerByPhone(phone)
		if err != nil {
			return CustomerRegistered{}, err
		}
		loaded.Replay = true
		return loaded, nil
	}
	if _, err := s.GetAdminUserByPhone(phone); err == nil {
		return CustomerRegistered{}, ErrPhoneTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return CustomerRegistered{}, err
	}
	if _, err := s.GetAdminUserByName(phone); err == nil {
		return CustomerRegistered{}, ErrPhoneTaken
	} else if !errors.Is(err, sql.ErrNoRows) {
		return CustomerRegistered{}, err
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return CustomerRegistered{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var roleID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = ? AND status = 'active'`, role).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CustomerRegistered{}, ErrPortalRole
		}
		return CustomerRegistered{}, err
	}
	res, err := tx.Exec(`
		INSERT INTO tenant (name, status, billing_cycle, metering_window, settlement_currency, billing_mode, kind, kyc_status)
		VALUES (?, 'active', 'monthly', 'hourly', 'CNY', 'prepaid', ?, 'none')`, displayName, tenantKind)
	if err != nil {
		return CustomerRegistered{}, err
	}
	tenantID, err := res.LastInsertId()
	if err != nil {
		return CustomerRegistered{}, err
	}
	res, err = tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status, phone, display_name)
		VALUES (?, ?, 'active', NULL, 'verified', ?, ?)`, phone, in.PasswordHash, phone, displayName)
	if err != nil {
		if isDupErr(err) {
			return CustomerRegistered{}, ErrPhoneTaken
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
		VALUES (?, ?, ?, 1, 'active')`, userID, tenantID, role); err != nil {
		return CustomerRegistered{}, err
	}
	if err := insertAccountTx(tx, tenantID, "CNY", false); err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO idempotency_record (idem_key, idem_type, biz_status, request_body_hash, resource_no)
		VALUES (?, ?, 'created', ?, ?)`, phone, IdemRegister, in.BodyHash, strconv.FormatInt(userID, 10)); err != nil {
		if isDupErr(err) {
			return CustomerRegistered{}, ErrPhoneTaken
		}
		return CustomerRegistered{}, err
	}
	if err := tx.Commit(); err != nil {
		return CustomerRegistered{}, err
	}
	return CustomerRegistered{UserID: userID, TenantID: tenantID}, nil
}

func (s *Store) loadCustomerByPhone(phone string) (CustomerRegistered, error) {
	u, err := s.GetAdminUserByPhone(phone)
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

func (s *Store) SavePhoneCode(phone, codeHash string, expire time.Time) error {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM phone_login_code
		WHERE phone = ? AND created_at >= ?`, phone, time.Now().Add(-60*time.Second)).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrPhoneCodeLimited
	}
	_, err = s.DB.Exec(`
		INSERT INTO phone_login_code (phone, code_hash, expire_at)
		VALUES (?, ?, ?)`, phone, codeHash, expire)
	return err
}

func (s *Store) ConsumePhoneCode(phone, codeHash string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	var hash string
	var expire time.Time
	var consumed sql.NullTime
	var attempts int
	err = tx.QueryRow(`
		SELECT id, code_hash, expire_at, consumed_at, attempts
		FROM phone_login_code WHERE phone = ?
		ORDER BY id DESC LIMIT 1 FOR UPDATE`, phone).Scan(&id, &hash, &expire, &consumed, &attempts)
	if errors.Is(err, sql.ErrNoRows) || consumed.Valid {
		return ErrPhoneCode
	}
	if err != nil {
		return err
	}
	if !expire.After(time.Now()) || attempts >= 5 {
		if _, err := tx.Exec(`UPDATE phone_login_code SET consumed_at = CURRENT_TIMESTAMP(3) WHERE id = ? AND consumed_at IS NULL`, id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return ErrPhoneCodeExpired
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(codeHash)) != 1 {
		attempts++
		if attempts >= 5 {
			if _, err := tx.Exec(`UPDATE phone_login_code SET attempts = ?, consumed_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, attempts, id); err != nil {
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
			return ErrPhoneCodeExpired
		}
		if _, err := tx.Exec(`UPDATE phone_login_code SET attempts = ? WHERE id = ?`, attempts, id); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return ErrPhoneCode
	}
	if _, err := tx.Exec(`UPDATE phone_login_code SET consumed_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}
