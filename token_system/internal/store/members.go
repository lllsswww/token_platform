package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var ErrKYCRequired = errors.New("kyc required")
var ErrPostpaidDenied = errors.New("postpaid denied")
var ErrCorporateDenied = errors.New("corporate denied")

type MemberRow struct {
	UserID      int64     `json:"user_id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name,omitempty"`
	RoleCode    string    `json:"role_code"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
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
	ID           int64      `json:"id"`
	TenantID     int64      `json:"tenant_id"`
	UserID       int64      `json:"user_id"`
	IDType       string     `json:"id_type"`
	IDMask       string     `json:"id_number_mask"`
	DocObjectKey string     `json:"doc_object_key,omitempty"`
	Status       string     `json:"status"`
	RejectReason string     `json:"reject_reason,omitempty"`
	VerifiedAt   *time.Time `json:"verified_at,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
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
		return errors.New("only an employee binding can be enabled or disabled")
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
		SELECT id, tenant_id, user_id, id_type, id_number_mask, IFNULL(doc_object_key, ''), status,
		       IFNULL(reject_reason, ''), verified_at, created_at
		FROM kyc_record WHERE tenant_id = ? ORDER BY id DESC LIMIT 1`, tenantID)
	return scanKYC(row)
}

func (s *Store) SubmitKYC(tenantID, userID int64, idType, numberHash, mask, objectKey string) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`
		INSERT INTO kyc_record (tenant_id, user_id, id_type, id_number_hash, id_number_mask, doc_object_key, status)
		VALUES (?, ?, ?, ?, ?, ?, 'submitted')`, tenantID, userID, idType, numberHash, mask, nullIfEmpty(objectKey))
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
		SELECT id, tenant_id, user_id, id_type, id_number_mask, IFNULL(doc_object_key, ''), status,
		       IFNULL(reject_reason, ''), verified_at, created_at
		FROM kyc_record WHERE id = ?`, id)
	return scanKYC(row)
}

func (s *Store) ListKYCReviews(status string) ([]KYCRecord, error) {
	q := `
		SELECT id, tenant_id, user_id, id_type, id_number_mask, IFNULL(doc_object_key, ''), status,
		       IFNULL(reject_reason, ''), verified_at, created_at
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
	var tenantID int64
	var status string
	if err := tx.QueryRow(`SELECT tenant_id, status FROM kyc_record WHERE id = ? FOR UPDATE`, id).Scan(&tenantID, &status); err != nil {
		return KYCRecord{}, err
	}
	if status == KYCVerified || status == "rejected" {
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return s.GetKYC(id)
	}
	next := "rejected"
	kycStatus := "rejected"
	if approve {
		next = KYCVerified
		kycStatus = KYCVerified
	}
	if _, err := tx.Exec(`
		UPDATE kyc_record
		SET status = ?, reject_reason = ?, verified_at = CASE WHEN ? = 'verified' THEN CURRENT_TIMESTAMP(3) ELSE NULL END
		WHERE id = ?`, next, nullIfEmpty(reason), next, id); err != nil {
		return KYCRecord{}, err
	}
	if _, err := tx.Exec(`UPDATE tenant SET kyc_status = ? WHERE id = ?`, kycStatus, tenantID); err != nil {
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

func scanKYC(sc interface{ Scan(dest ...any) error }) (KYCRecord, error) {
	var r KYCRecord
	var verified sql.NullTime
	if err := sc.Scan(&r.ID, &r.TenantID, &r.UserID, &r.IDType, &r.IDMask, &r.DocObjectKey, &r.Status, &r.RejectReason, &verified, &r.CreatedAt); err != nil {
		return KYCRecord{}, err
	}
	if verified.Valid {
		t := verified.Time
		r.VerifiedAt = &t
	}
	return r, nil
}
