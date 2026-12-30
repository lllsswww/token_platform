package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var ErrKYCMethod = errors.New("kyc method")
var ErrKYCPayment = errors.New("kyc payment closed")
var ErrKYCNotDispatched = errors.New("kyc payment not dispatched")

// kycPaymentMaxAttempts is how many wrong amounts close the application.
// The amount itself is never returned to the applicant, and the range is 0.01–9.99.
const kycPaymentMaxAttempts = 3

// PaymentMiss is a wrong corporate-verification amount. Closed means the application was rejected.
type PaymentMiss struct {
	Attempts int
	Closed   bool
}

func (e *PaymentMiss) Error() string { return "amount mismatch" }

type EnterpriseKYC struct {
	TenantID        int64
	UserID          int64
	CompanyName     string
	CreditHash      string
	CreditMask      string
	LegalPerson     string
	ApplicantRole   string
	LicenseKey      string
	AuthKey         string
	VerifyMethod    string
	CreditCode      string
	LegalIDHash     string
	LegalIDMask     string
	BankAccountName string
	BankName        string
	BankAccountNo   string
}

func (s *Store) SubmitEnterpriseKYC(in EnterpriseKYC) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockTenant(tx, in.TenantID); err != nil {
		return KYCRecord{}, err
	}
	if open, err := kycIsOpen(tx, in.TenantID); err != nil {
		return KYCRecord{}, err
	} else if open {
		return KYCRecord{}, ErrKYCOpen
	}
	var done int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM kyc_record
		WHERE tenant_id = ? AND subject = 'enterprise' AND status = 'verified'`, in.TenantID).Scan(&done); err != nil {
		return KYCRecord{}, err
	}
	if done > 0 {
		return KYCRecord{}, ErrKYCDone
	}
	status := "submitted"
	if in.VerifyMethod == "corporate_payment" {
		status = "reviewing"
	}
	res, err := tx.Exec(`
		INSERT INTO kyc_record (
			tenant_id, user_id, subject, id_type, id_number_hash, id_number_mask,
			doc_object_key, company_name, legal_person, applicant_role,
			license_object_key, auth_object_key, verify_method, status,
			credit_code, legal_id_hash, legal_id_mask)
		VALUES (?, ?, 'enterprise', '营业执照', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		in.TenantID, in.UserID, in.CreditHash, in.CreditMask, nullIfEmpty(in.LicenseKey),
		in.CompanyName, in.LegalPerson, in.ApplicantRole, in.LicenseKey, nullIfEmpty(in.AuthKey),
		in.VerifyMethod, status, nullIfEmpty(in.CreditCode), nullIfEmpty(in.LegalIDHash), nullIfEmpty(in.LegalIDMask))
	if err != nil {
		return KYCRecord{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return KYCRecord{}, err
	}
	if in.VerifyMethod == "corporate_payment" {
		amount, err := newChallengeAmount()
		if err != nil {
			return KYCRecord{}, err
		}
		if _, err := tx.Exec(`
			INSERT INTO kyc_payment_challenge (
				kyc_id, tenant_id, expected_amount, status, payee_name, payee_bank, payee_account)
			VALUES (?, ?, ?, 'awaiting_dispatch', ?, ?, ?)`,
			id, in.TenantID, amount, in.BankAccountName, in.BankName, in.BankAccountNo); err != nil {
			return KYCRecord{}, err
		}
	}
	if _, err := tx.Exec(`UPDATE tenant SET kyc_status = ? WHERE id = ?`, status, in.TenantID); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(id)
}

func (s *Store) MarkKYCReviewing(id, tenantID int64, certifyID string) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var gotTenant int64
	var status, method string
	if err := tx.QueryRow(`
		SELECT tenant_id, status, IFNULL(verify_method, '')
		FROM kyc_record WHERE id = ? FOR UPDATE`, id).Scan(&gotTenant, &status, &method); err != nil {
		return KYCRecord{}, err
	}
	if gotTenant != tenantID {
		return KYCRecord{}, sql.ErrNoRows
	}
	if method != "face" {
		return KYCRecord{}, ErrKYCMethod
	}
	if certify := strings.TrimSpace(certifyID); certify != "" {
		if _, err := tx.Exec(`UPDATE kyc_record SET face_certify_id = ? WHERE id = ?`, certify, id); err != nil {
			return KYCRecord{}, err
		}
	}
	if status == "reviewing" || status == KYCVerified || status == "rejected" {
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return s.GetKYC(id)
	}
	if status != "submitted" {
		return KYCRecord{}, ErrKYCMethod
	}
	if _, err := tx.Exec(`UPDATE kyc_record SET status = 'reviewing' WHERE id = ?`, id); err != nil {
		return KYCRecord{}, err
	}
	if _, err := tx.Exec(`UPDATE tenant SET kyc_status = 'reviewing' WHERE id = ?`, tenantID); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(id)
}

func (s *Store) SettleKYCPayment(kycID, tenantID int64, amount string) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var gotTenant, userID int64
	var status, method, subject, company string
	if err := tx.QueryRow(`
		SELECT tenant_id, user_id, status, IFNULL(subject, 'personal'), IFNULL(company_name, ''), IFNULL(verify_method, '')
		FROM kyc_record WHERE id = ? FOR UPDATE`, kycID).Scan(&gotTenant, &userID, &status, &subject, &company, &method); err != nil {
		return KYCRecord{}, err
	}
	if gotTenant != tenantID {
		return KYCRecord{}, sql.ErrNoRows
	}
	if method != "corporate_payment" {
		return KYCRecord{}, ErrKYCMethod
	}
	if status == KYCVerified || status == "rejected" {
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return s.GetKYC(kycID)
	}
	var expected string
	var attempts int
	var challengeStatus string
	if err := tx.QueryRow(`
		SELECT expected_amount, attempts, status
		FROM kyc_payment_challenge WHERE kyc_id = ? FOR UPDATE`, kycID).Scan(&expected, &attempts, &challengeStatus); err != nil {
		return KYCRecord{}, err
	}
	if challengeStatus == "awaiting_dispatch" {
		return KYCRecord{}, ErrKYCNotDispatched
	}
	if challengeStatus != "pending" {
		return KYCRecord{}, ErrKYCPayment
	}
	if !MoneyEqual(expected, amount) {
		attempts++
		if attempts >= kycPaymentMaxAttempts {
			if _, err := tx.Exec(`
				UPDATE kyc_payment_challenge SET attempts = ?, status = 'failed' WHERE kyc_id = ?`, attempts, kycID); err != nil {
				return KYCRecord{}, err
			}
			if err := decideKYC(tx, kycID, tenantID, userID, subject, company, false, "对公金额核对失败"); err != nil {
				return KYCRecord{}, err
			}
			if err := tx.Commit(); err != nil {
				return KYCRecord{}, err
			}
			rec, err := s.GetKYC(kycID)
			if err != nil {
				return KYCRecord{}, err
			}
			return rec, &PaymentMiss{Attempts: attempts, Closed: true}
		}
		if _, err := tx.Exec(`UPDATE kyc_payment_challenge SET attempts = ? WHERE kyc_id = ?`, attempts, kycID); err != nil {
			return KYCRecord{}, err
		}
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return KYCRecord{}, &PaymentMiss{Attempts: attempts}
	}
	if _, err := tx.Exec(`
		UPDATE kyc_payment_challenge
		SET status = 'matched', matched_at = CURRENT_TIMESTAMP(3)
		WHERE kyc_id = ?`, kycID); err != nil {
		return KYCRecord{}, err
	}
	if err := decideKYC(tx, kycID, tenantID, userID, subject, company, true, ""); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(kycID)
}

func (s *Store) KYCPaymentOf(kycID int64) (KYCPayment, error) {
	var p KYCPayment
	var raw []byte
	err := s.DB.QueryRow(`
		SELECT expected_amount, status, attempts,
		       IFNULL(payee_name, ''), IFNULL(payee_bank, ''), IFNULL(payee_account, '')
		FROM kyc_payment_challenge WHERE kyc_id = ?`, kycID).Scan(
		&raw, &p.Status, &p.Attempts, &p.AccountName, &p.Bank, &p.AccountNo)
	if err != nil {
		return KYCPayment{}, err
	}
	p.ExpectedAmount = strings.TrimSpace(string(raw))
	return p, nil
}

// DispatchKYCPayment records that staff have sent the random amount to the enterprise account.
// Repeating it after the transfer is already marked is a no-op.
func (s *Store) DispatchKYCPayment(kycID int64) (KYCRecord, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return KYCRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var method, status string
	if err := tx.QueryRow(`
		SELECT IFNULL(verify_method, ''), status FROM kyc_record WHERE id = ? FOR UPDATE`, kycID).Scan(&method, &status); err != nil {
		return KYCRecord{}, err
	}
	if method != "corporate_payment" {
		return KYCRecord{}, ErrKYCMethod
	}
	if status == KYCVerified || status == "rejected" {
		return KYCRecord{}, ErrKYCPayment
	}
	var challengeStatus string
	if err := tx.QueryRow(`
		SELECT status FROM kyc_payment_challenge WHERE kyc_id = ? FOR UPDATE`, kycID).Scan(&challengeStatus); err != nil {
		return KYCRecord{}, err
	}
	if challengeStatus == "pending" || challengeStatus == "matched" {
		if err := tx.Commit(); err != nil {
			return KYCRecord{}, err
		}
		return s.GetKYC(kycID)
	}
	if challengeStatus != "awaiting_dispatch" {
		return KYCRecord{}, ErrKYCPayment
	}
	if _, err := tx.Exec(`
		UPDATE kyc_payment_challenge
		SET status = 'pending', dispatched_at = CURRENT_TIMESTAMP(3)
		WHERE kyc_id = ?`, kycID); err != nil {
		return KYCRecord{}, err
	}
	if err := tx.Commit(); err != nil {
		return KYCRecord{}, err
	}
	return s.GetKYC(kycID)
}

func decideKYC(tx *sql.Tx, id, tenantID, userID int64, subject, company string, approve bool, reason string) error {
	next := "rejected"
	if approve {
		next = KYCVerified
	}
	if _, err := tx.Exec(`
		UPDATE kyc_record
		SET status = ?, reject_reason = ?, verified_at = CASE WHEN ? = 'verified' THEN CURRENT_TIMESTAMP(3) ELSE NULL END
		WHERE id = ?`, next, nullIfEmpty(reason), next, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE tenant SET kyc_status = ? WHERE id = ?`, next, tenantID); err != nil {
		return err
	}
	if approve && subject == "enterprise" {
		return promoteEnterpriseAdmin(tx, tenantID, userID, company)
	}
	return nil
}

// promoteEnterpriseAdmin turns the applicant into the tenant admin on the same tenant.
// An account that is already tenant_admin stays that way.
func promoteEnterpriseAdmin(tx *sql.Tx, tenantID, userID int64, company string) error {
	company = strings.TrimSpace(company)
	var err error
	if company != "" {
		_, err = tx.Exec(`UPDATE tenant SET kind = 'enterprise', name = ? WHERE id = ?`, company, tenantID)
	} else {
		_, err = tx.Exec(`UPDATE tenant SET kind = 'enterprise' WHERE id = ?`, tenantID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`
		UPDATE user_tenant_binding
		SET role_code = 'tenant_admin'
		WHERE tenant_id = ? AND user_id = ? AND role_code = 'individual'`, tenantID, userID); err != nil {
		return err
	}
	var adminID, individualID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = 'tenant_admin' AND status = 'active'`).Scan(&adminID); err != nil {
		return err
	}
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = 'individual' AND status = 'active'`).Scan(&individualID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT IGNORE INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, adminID); err != nil {
		return err
	}
	_, err = tx.Exec(`
		DELETE FROM admin_user_role
		WHERE user_id = ? AND role_id = ?
		  AND NOT EXISTS (
		    SELECT 1 FROM user_tenant_binding
		    WHERE user_id = ? AND role_code = 'individual' AND status <> 'disabled'
		  )`, userID, individualID, userID)
	return err
}

func lockTenant(tx *sql.Tx, tenantID int64) error {
	var id int64
	err := tx.QueryRow(`SELECT id FROM tenant WHERE id = ? FOR UPDATE`, tenantID).Scan(&id)
	return err
}

func kycIsOpen(tx *sql.Tx, tenantID int64) (bool, error) {
	var n int
	err := tx.QueryRow(`
		SELECT COUNT(*) FROM kyc_record
		WHERE tenant_id = ? AND status IN ('submitted', 'reviewing')`, tenantID).Scan(&n)
	return n > 0, err
}

func newChallengeAmount() (string, error) {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	n := (int(b[0])<<8|int(b[1]))%999 + 1
	return fmt.Sprintf("%d.%02d", n/100, n%100), nil
}

// MoneyEqual compares decimal amounts to 4 places. 0.37 and 0.3700 match.
func MoneyEqual(a, b string) bool {
	ca, ea := moneyCents(a)
	cb, eb := moneyCents(b)
	return ea == nil && eb == nil && ca == cb
}

func moneyCents(raw string) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "-") {
		return 0, errors.New("invalid amount")
	}
	parts := strings.Split(raw, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, errors.New("invalid amount")
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, err
	}
	frac := "0000"
	if len(parts) == 2 {
		f := parts[1]
		if f == "" || len(f) > 4 {
			return 0, errors.New("invalid amount")
		}
		for _, r := range f {
			if r < '0' || r > '9' {
				return 0, errors.New("invalid amount")
			}
		}
		for len(f) < 4 {
			f += "0"
		}
		frac = f
	}
	n, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, err
	}
	return whole*10000 + n, nil
}
