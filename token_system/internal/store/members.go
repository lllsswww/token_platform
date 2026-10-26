package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrKYCRequired = errors.New("kyc required")
var ErrKYCOpen = errors.New("kyc open")
var ErrKYCDone = errors.New("enterprise kyc already verified")
var ErrPostpaidDenied = errors.New("postpaid denied")
var ErrCorporateDenied = errors.New("corporate denied")
var ErrSubAccountDenied = errors.New("sub account denied")
var ErrMainAccountRequired = errors.New("main account required")

type MemberRow struct {
	UserID      int64     `json:"user_id"`
	TenantID    int64     `json:"tenant_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name,omitempty"`
	RoleCode    string    `json:"role_code"`
	AccountKind string    `json:"account_kind"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

// AccountKind maps a tenant binding onto the public-cloud account model.
// The tenant is the main account. tenant_user logins are sub-accounts under it.
// NormalizeDisplayName trims a optional label. MySQL counts characters, not bytes.
func NormalizeDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) > 128 {
		return "", errors.New("display name too long")
	}
	return name, nil
}

func AccountKind(roleCode string) string {
	switch roleCode {
	case "tenant_admin", "individual":
		return "main"
	case "tenant_user":
		return "sub"
	default:
		return ""
	}
}

type EmailDomain struct {
	ID         int64      `json:"id"`
	TenantID   int64      `json:"tenant_id"`
	Domain     string     `json:"domain"`
	Status     string     `json:"status"`
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type KYCRecord struct {
	ID               int64       `json:"id"`
	TenantID         int64       `json:"tenant_id"`
	UserID           int64       `json:"user_id"`
	Subject          string      `json:"subject,omitempty"`
	IDType           string      `json:"id_type"`
	IDMask           string      `json:"id_number_mask"`
	DocObjectKey     string      `json:"doc_object_key,omitempty"`
	CompanyName      string      `json:"company_name,omitempty"`
	LegalPerson      string      `json:"legal_person,omitempty"`
	ApplicantRole    string      `json:"applicant_role,omitempty"`
	LicenseObjectKey string      `json:"license_object_key,omitempty"`
	AuthObjectKey    string      `json:"auth_object_key,omitempty"`
	VerifyMethod     string      `json:"verify_method,omitempty"`
	Status           string      `json:"status"`
	RejectReason     string      `json:"reject_reason,omitempty"`
	VerifiedAt       *time.Time  `json:"verified_at,omitempty"`
	CreatedAt        time.Time   `json:"created_at"`
	Payment          *KYCPayment `json:"payment,omitempty"`
}

type KYCPayment struct {
	ExpectedAmount string `json:"expected_amount"`
	AccountName    string `json:"account_name"`
	Bank           string `json:"bank"`
	AccountNo      string `json:"account_no"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
}

func NormalizeDomain(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "https://")
	d = strings.TrimPrefix(d, "http://")
	d = strings.Trim(d, ".")
	if i := strings.Index(d, "/"); i >= 0 {
		d = d[:i]
	}
	if strings.Contains(d, "@") || !strings.Contains(d, ".") || strings.ContainsAny(d, " \t") || len(d) < 4 || len(d) > 255 {
		return "", errors.New("invalid domain")
	}
	return d, nil
}

func (s *Store) UserInTenant(userID, tenantID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding
		WHERE user_id = ? AND tenant_id = ? AND status <> 'disabled'`, userID, tenantID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (s *Store) ListMembers(tenantID int64) ([]MemberRow, error) {
	rows, err := s.DB.Query(`
		SELECT u.id, IFNULL(u.email, ''), IFNULL(u.display_name, ''), b.role_code, b.status, b.created_at
		FROM user_tenant_binding b
		JOIN admin_user u ON u.id = b.user_id
		WHERE b.tenant_id = ?
		ORDER BY b.created_at ASC, u.id ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MemberRow, 0)
	for rows.Next() {
		var m MemberRow
		if err := rows.Scan(&m.UserID, &m.Email, &m.DisplayName, &m.RoleCode, &m.Status, &m.CreatedAt); err != nil {
			return nil, err
		}
		finishMember(&m, tenantID)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetMemberStatus(tenantID, userID int64, status string) error {
	if status != "active" && status != "disabled" && status != "pending" {
		return errors.New("status must be active, pending or disabled")
	}
	var role string
	err := s.DB.QueryRow(`
		SELECT role_code FROM user_tenant_binding WHERE tenant_id = ? AND user_id = ?`, tenantID, userID).Scan(&role)
	if err != nil {
		return err
	}
	if role != "tenant_user" {
		return errors.New("only a sub account can be enabled or disabled")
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
	res, err := s.DB.Exec(`
		UPDATE user_tenant_binding SET status = ? WHERE tenant_id = ? AND user_id = ? AND role_code = 'tenant_user'`,
		status, tenantID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ActiveMember(tenantID, userID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding
		WHERE tenant_id = ? AND user_id = ? AND status = 'active'`, tenantID, userID).Scan(&n)
	return n > 0, err
}

// CreateSubAccount opens a login on an existing enterprise tenant.
// The tenant is the main account: this does not create a tenant or a billing account.
// Usage, permissions, and bills stay on tenantID.
func (s *Store) CreateSubAccount(tenantID int64, email, displayName, passwordHash string) (MemberRow, error) {
	displayName, err := NormalizeDisplayName(displayName)
	if err != nil {
		return MemberRow{}, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return MemberRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var kind string
	err = tx.QueryRow(`SELECT IFNULL(kind, 'enterprise') FROM tenant WHERE id = ? FOR UPDATE`, tenantID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return MemberRow{}, sql.ErrNoRows
	}
	if err != nil {
		return MemberRow{}, err
	}
	if kind != TenantEnterprise {
		return MemberRow{}, ErrSubAccountDenied
	}
	var admins int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding
		WHERE tenant_id = ? AND role_code = 'tenant_admin' AND status = 'active'`, tenantID).Scan(&admins); err != nil {
		return MemberRow{}, err
	}
	if admins == 0 {
		return MemberRow{}, ErrMainAccountRequired
	}
	userID, _, err := s.insertPortalUser(tx, email, passwordHash, tenantID, "tenant_user", "active")
	if err != nil {
		return MemberRow{}, err
	}
	if _, err := tx.Exec(`UPDATE admin_user SET email_status = 'verified', display_name = ? WHERE id = ?`, nullIfEmpty(displayName), userID); err != nil {
		return MemberRow{}, err
	}
	if err := tx.Commit(); err != nil {
		return MemberRow{}, err
	}
	return s.GetMember(tenantID, userID)
}

func (s *Store) GetMember(tenantID, userID int64) (MemberRow, error) {
	var m MemberRow
	err := s.DB.QueryRow(`
		SELECT u.id, IFNULL(u.email, ''), IFNULL(u.display_name, ''), b.role_code, b.status, b.created_at
		FROM user_tenant_binding b
		JOIN admin_user u ON u.id = b.user_id
		WHERE b.tenant_id = ? AND b.user_id = ?`, tenantID, userID).Scan(
		&m.UserID, &m.Email, &m.DisplayName, &m.RoleCode, &m.Status, &m.CreatedAt)
	if err != nil {
		return MemberRow{}, err
	}
	finishMember(&m, tenantID)
	return m, nil
}

func finishMember(m *MemberRow, tenantID int64) {
	m.TenantID = tenantID
	m.AccountKind = AccountKind(m.RoleCode)
}

func (s *Store) CreateInvite(tenantID int64, email, codeHash string, expire time.Time) error {
	_, err := s.DB.Exec(`
		INSERT INTO member_invite (tenant_id, email, code_hash, expire_at)
		VALUES (?, ?, ?, ?)`, tenantID, email, codeHash, expire)
	if isDupErr(err) {
		return ErrDuplicate
	}
	return err
}

func (s *Store) ListEmailDomains(tenantID int64) ([]EmailDomain, error) {
	rows, err := s.DB.Query(`
		SELECT id, tenant_id, domain, status, verified_at, created_at
		FROM tenant_email_domain WHERE tenant_id = ? ORDER BY id ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EmailDomain, 0)
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) CreateEmailDomain(tenantID int64, domain, tokenHash string) (int64, error) {
	var owner int64
	var status string
	err := s.DB.QueryRow(`SELECT tenant_id, status FROM tenant_email_domain WHERE domain = ?`, domain).Scan(&owner, &status)
	if err == nil {
		if owner != tenantID || status == "verified" {
			return 0, ErrDomainConflict
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if owner == tenantID {
		_, err = s.DB.Exec(`UPDATE tenant_email_domain SET token_hash = ?, status = 'pending' WHERE tenant_id = ? AND domain = ?`, tokenHash, tenantID, domain)
		if err != nil {
			return 0, err
		}
		var id int64
		err = s.DB.QueryRow(`SELECT id FROM tenant_email_domain WHERE domain = ?`, domain).Scan(&id)
		return id, err
	}
	res, err := s.DB.Exec(`
		INSERT INTO tenant_email_domain (tenant_id, domain, status, token_hash)
		VALUES (?, ?, 'pending', ?)`, tenantID, domain, tokenHash)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDomainConflict
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) VerifyEmailDomain(tenantID int64, tokenHash string) error {
	res, err := s.DB.Exec(`
		UPDATE tenant_email_domain
		SET status = 'verified', verified_at = CURRENT_TIMESTAMP(3), token_hash = NULL
		WHERE tenant_id = ? AND token_hash = ? AND status = 'pending'`, tenantID, tokenHash)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrVerifyToken
	}
	return nil
}

func (s *Store) TenantKYCVerified(tenantID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM kyc_record WHERE tenant_id = ? AND status = 'verified'`, tenantID).Scan(&n)
	return n > 0, err
}

func (s *Store) LatestKYC(tenantID int64) (KYCRecord, error) {
	row := s.DB.QueryRow(`
		SELECT `+kycColumns+`
		FROM kyc_record WHERE tenant_id = ? ORDER BY id DESC LIMIT 1`, tenantID)
	return scanKYC(row)
}

func (s *Store) SubmitKYC(tenantID, userID int64, idType, numberHash, mask, objectKey string) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTenant(tx, tenantID); err != nil {
		return KYCRecord{}, err
	}
	if open, err := kycIsOpen(tx, tenantID); err != nil {
		return KYCRecord{}, err
	} else if open {
		return KYCRecord{}, ErrKYCOpen
	}
	res, err := tx.Exec(`
		INSERT INTO kyc_record (tenant_id, user_id, subject, id_type, id_number_hash, id_number_mask, doc_object_key, status)
		VALUES (?, ?, 'personal', ?, ?, ?, ?, 'submitted')`, tenantID, userID, idType, numberHash, mask, nullIfEmpty(objectKey))
	if err != nil {
		return KYCRecord{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return KYCRecord{}, err
	}
	if _, err := tx.Exec(`UPDATE tenant SET kyc_status = 'submitted' WHERE id = ?`, tenantID); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(id)
}

func (s *Store) GetKYC(id int64) (KYCRecord, error) {
	row := s.DB.QueryRow(`
		SELECT `+kycColumns+`
		FROM kyc_record WHERE id = ?`, id)
	return scanKYC(row)
}

func (s *Store) ListKYCReviews(status string) ([]KYCRecord, error) {
	q := `
		SELECT ` + kycColumns + `
		FROM kyc_record`
	args := []any{}
	if status != "" && status != "all" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY id DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]KYCRecord, 0)
	for rows.Next() {
		rec, err := scanKYC(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) ReviewKYC(id int64, approve bool, reason string) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var tenantID, userID int64
	var status, subject, company string
	if err := tx.QueryRow(`
		SELECT tenant_id, user_id, status, IFNULL(subject, 'personal'), IFNULL(company_name, '')
		FROM kyc_record WHERE id = ? FOR UPDATE`, id).Scan(&tenantID, &userID, &status, &subject, &company); err != nil {
		return KYCRecord{}, err
	}
	if status == KYCVerified || status == "rejected" {
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return s.GetKYC(id)
	}
	if err := decideKYC(tx, id, tenantID, userID, subject, company, approve, reason); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(id)
}

func (s *Store) InsertCorporateTransfer(tenantID, userID int64, amount string) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO corporate_transfer (tenant_id, user_id, amount, status)
		VALUES (?, ?, ?, 'submitted')`, tenantID, userID, amount)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func HashSecret(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

func MaskIDNumber(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) <= 4 {
		return "****"
	}
	return strings.Repeat("*", len(raw)-4) + raw[len(raw)-4:]
}

func scanDomain(sc interface{ Scan(dest ...any) error }) (EmailDomain, error) {
	var d EmailDomain
	var verified sql.NullTime
	if err := sc.Scan(&d.ID, &d.TenantID, &d.Domain, &d.Status, &verified, &d.CreatedAt); err != nil {
		return EmailDomain{}, err
	}
	if verified.Valid {
		t := verified.Time
		d.VerifiedAt = &t
	}
	return d, nil
}

const kycColumns = `id, tenant_id, user_id, IFNULL(subject, 'personal'), id_type, id_number_mask,
	IFNULL(doc_object_key, ''), IFNULL(company_name, ''), IFNULL(legal_person, ''),
	IFNULL(applicant_role, ''), IFNULL(license_object_key, ''), IFNULL(auth_object_key, ''),
	IFNULL(verify_method, ''), status, IFNULL(reject_reason, ''), verified_at, created_at`

func scanKYC(sc interface{ Scan(dest ...any) error }) (KYCRecord, error) {
	var r KYCRecord
	var verified sql.NullTime
	if err := sc.Scan(
		&r.ID, &r.TenantID, &r.UserID, &r.Subject, &r.IDType, &r.IDMask, &r.DocObjectKey,
		&r.CompanyName, &r.LegalPerson, &r.ApplicantRole, &r.LicenseObjectKey, &r.AuthObjectKey,
		&r.VerifyMethod, &r.Status, &r.RejectReason, &verified, &r.CreatedAt,
	); err != nil {
		return KYCRecord{}, err
	}
	if verified.Valid {
		t := verified.Time
		r.VerifiedAt = &t
	}
	return r, nil
}
