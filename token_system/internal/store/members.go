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
	UserID             int64     `json:"user_id"`
	TenantID           int64     `json:"tenant_id"`
	Email              string    `json:"email"`
	Phone              string    `json:"phone"`
	EmailStatus        string    `json:"email_status"`
	DisplayName        string    `json:"display_name,omitempty"`
	RoleCode           string    `json:"role_code"`
	AccountKind        string    `json:"account_kind"`
	Status             string    `json:"status"`
	CreatedAt          time.Time `json:"created_at"`
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	BudgetID           int64     `json:"budget_id,omitempty"`
	BudgetLimit        string    `json:"budget_limit,omitempty"`
	BudgetSpent        string    `json:"budget_spent,omitempty"`
	BudgetAction       string    `json:"budget_action,omitempty"`
	BudgetStatus       string    `json:"budget_status,omitempty"`
	FrozenKeys         int       `json:"frozen_keys"`
	LiveKeys           int       `json:"live_keys"`
	MonthTokens        int64     `json:"month_tokens"`
	MonthRequests      int64     `json:"month_requests"`
}

type MemberStatusResult struct {
	Status                   string   `json:"status"`
	FrozenKeys               int      `json:"frozen_keys"`
	BudgetsDisabled          int      `json:"budgets_disabled"`
	FrozenKeysRemaining      int      `json:"frozen_keys_remaining"`
	BudgetsDisabledRemaining int      `json:"budgets_disabled_remaining"`
	TokenHashes              []string `json:"-"`
}

const memberSelect = `
	SELECT u.id, IFNULL(u.email, ''), IFNULL(u.display_name, ''), IFNULL(u.phone, ''), IFNULL(u.email_status, ''),
	       b.role_code, b.status, b.created_at,
	       IFNULL(u.must_change_password, 0),
	       IFNULL(sb.id, 0), IFNULL(CAST(sb.limit_amount AS CHAR), ''), IFNULL(sb.action, ''), IFNULL(sb.status, ''),
	       IFNULL(CAST(su.spent AS CHAR), '0'),
	       (SELECT IFNULL(SUM(e.total_tokens), 0) FROM usage_event e
	          JOIN token tk ON tk.id = e.token_id
	          WHERE tk.tenant_id = b.tenant_id AND tk.user_id = u.id
	            AND e.created_at >= DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-01')
	            AND e.created_at < DATE_ADD(DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-01'), INTERVAL 1 MONTH)
	            AND e.status_code >= 200 AND e.status_code < 400 AND e.usage_incomplete = 0),
	       (SELECT COUNT(*) FROM usage_event e
	          JOIN token tk ON tk.id = e.token_id
	          WHERE tk.tenant_id = b.tenant_id AND tk.user_id = u.id
	            AND e.created_at >= DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-01')
	            AND e.created_at < DATE_ADD(DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-01'), INTERVAL 1 MONTH)
	            AND e.status_code >= 200 AND e.status_code < 400 AND e.usage_incomplete = 0),
	       (SELECT COUNT(*) FROM token tk WHERE tk.tenant_id = b.tenant_id AND tk.user_id = u.id AND tk.status = 'frozen'),
	       (SELECT COUNT(*) FROM token tk WHERE tk.tenant_id = b.tenant_id AND tk.user_id = u.id AND tk.status IN ('active', 'pending', 'rotating'))
	FROM user_tenant_binding b
	JOIN admin_user u ON u.id = b.user_id
	LEFT JOIN spend_budget sb ON sb.tenant_id = b.tenant_id AND sb.scope = 'member' AND sb.scope_id = u.id AND sb.period = 'monthly'
	LEFT JOIN spend_budget_usage su ON su.budget_id = sb.id AND su.period_key = DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m')`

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
	CreditCode       string      `json:"-"`
	LegalIDHash      string      `json:"-"`
	LegalIDMask      string      `json:"legal_id_mask,omitempty"`
	FaceCertifyID    string      `json:"-"`
	Payment          *KYCPayment `json:"payment,omitempty"`
}

type KYCPayment struct {
	ExpectedAmount string `json:"expected_amount"`
	AccountName    string `json:"account_name"`
	Bank           string `json:"bank"`
	AccountNo      string `json:"account_no"`
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	Dispatched     bool   `json:"dispatched"`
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
	rows, err := s.DB.Query(memberSelect+`
		WHERE b.tenant_id = ?
		ORDER BY b.created_at ASC, u.id ASC`, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MemberRow, 0)
	for rows.Next() {
		m, err := scanMember(rows, tenantID)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SetMemberStatus(tenantID, userID int64, status string) (MemberStatusResult, error) {
	var out MemberStatusResult
	if status != "active" && status != "disabled" && status != "pending" {
		return out, errors.New("status must be active, pending or disabled")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	var role string
	err = tx.QueryRow(`
		SELECT role_code FROM user_tenant_binding WHERE tenant_id = ? AND user_id = ? FOR UPDATE`, tenantID, userID).Scan(&role)
	if err != nil {
		return out, err
	}
	if role != "tenant_user" {
		return out, errors.New("only a sub account can be enabled or disabled")
	}
	if status == "active" {
		var n int
		if err := tx.QueryRow(`
			SELECT COUNT(*) FROM user_tenant_binding
			WHERE user_id = ? AND status = 'active' AND tenant_id <> ?`, userID, tenantID).Scan(&n); err != nil {
			return out, err
		}
		if n > 0 {
			return out, ErrMixedIdentity
		}
	}
	res, err := tx.Exec(`
		UPDATE user_tenant_binding SET status = ? WHERE tenant_id = ? AND user_id = ? AND role_code = 'tenant_user'`,
		status, tenantID, userID)
	if err != nil {
		return out, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return out, sql.ErrNoRows
	}
	if status == "disabled" {
		res, err = tx.Exec(`
			UPDATE token SET status = 'frozen'
			WHERE tenant_id = ? AND user_id = ? AND status IN ('pending', 'active', 'rotating')`, tenantID, userID)
		if err != nil {
			return out, err
		}
		frozen, _ := res.RowsAffected()
		out.FrozenKeys = int(frozen)
		res, err = tx.Exec(`
			UPDATE spend_budget SET status = 'disabled'
			WHERE tenant_id = ? AND scope = 'member' AND scope_id = ? AND period = 'monthly' AND status <> 'disabled'`,
			tenantID, userID)
		if err != nil {
			return out, err
		}
		stopped, _ := res.RowsAffected()
		out.BudgetsDisabled = int(stopped)
	}
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM token WHERE tenant_id = ? AND user_id = ? AND status = 'frozen'`, tenantID, userID).Scan(&out.FrozenKeysRemaining); err != nil {
		return out, err
	}
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM spend_budget
		WHERE tenant_id = ? AND scope = 'member' AND scope_id = ? AND period = 'monthly' AND status = 'disabled'`,
		tenantID, userID).Scan(&out.BudgetsDisabledRemaining); err != nil {
		return out, err
	}
	hashes, err := tokenHashes(tx, tenantID, userID)
	if err != nil {
		return out, err
	}
	if err := tx.Commit(); err != nil {
		return out, err
	}
	out.Status = status
	out.TokenHashes = hashes
	return out, nil
}

func tokenHashes(tx *sql.Tx, tenantID, userID int64) ([]string, error) {
	rows, err := tx.Query(`
		SELECT token_hash FROM token WHERE tenant_id = ? AND user_id = ? AND status <> 'revoked'`, tenantID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) ActiveMember(tenantID, userID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding
		WHERE tenant_id = ? AND user_id = ? AND status = 'active'`, tenantID, userID).Scan(&n)
	return n > 0, err
}

// CreateSubAccount opens a phone login on an existing enterprise tenant.
// The tenant is the main account: this does not create a tenant or a billing account.
// The login name is the phone. Email stays empty until the person binds one.
func (s *Store) CreateSubAccount(tenantID int64, phone, displayName, passwordHash string) (MemberRow, error) {
	displayName, err := NormalizeDisplayName(displayName)
	if err != nil {
		return MemberRow{}, err
	}
	if displayName == "" {
		return MemberRow{}, ErrDisplayName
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
	var taken int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE phone = ? OR name = ?`, phone, phone).Scan(&taken); err != nil {
		return MemberRow{}, err
	}
	if taken > 0 {
		return MemberRow{}, ErrPhoneTaken
	}
	var roleID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = 'tenant_user' AND status = 'active'`).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MemberRow{}, ErrPortalRole
		}
		return MemberRow{}, err
	}
	res, err := tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status, phone, display_name, must_change_password)
		VALUES (?, ?, 'active', NULL, 'unbound', ?, ?, 1)`, phone, passwordHash, phone, displayName)
	if err != nil {
		if isDupErr(err) {
			return MemberRow{}, ErrPhoneTaken
		}
		return MemberRow{}, err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return MemberRow{}, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, roleID); err != nil {
		return MemberRow{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, 'tenant_user', 1, 'active')`, userID, tenantID); err != nil {
		return MemberRow{}, err
	}
	if err := tx.Commit(); err != nil {
		return MemberRow{}, err
	}
	return s.GetMember(tenantID, userID)
}

// DeleteUnreadySubAccount removes a sub account that has not finished the first password change.
// It revokes that user's live keys and frees the phone when no other tenant binding remains.
func (s *Store) DeleteUnreadySubAccount(tenantID, userID int64) ([]string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var role string
	err = tx.QueryRow(`
		SELECT role_code FROM user_tenant_binding
		WHERE tenant_id = ? AND user_id = ? FOR UPDATE`, tenantID, userID).Scan(&role)
	if err != nil {
		return nil, err
	}
	if role != "tenant_user" {
		return nil, ErrSubAccountDeleteDenied
	}
	var must int
	if err := tx.QueryRow(`SELECT IFNULL(must_change_password, 0) FROM admin_user WHERE id = ? FOR UPDATE`, userID).Scan(&must); err != nil {
		return nil, err
	}
	if must != 1 {
		return nil, ErrSubAccountDeleteDenied
	}
	hashes, err := tokenHashes(tx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`
		UPDATE token SET status = 'revoked', revoked_at = CURRENT_TIMESTAMP(3)
		WHERE tenant_id = ? AND user_id = ? AND status <> 'revoked'`, tenantID, userID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM user_tenant_binding WHERE tenant_id = ? AND user_id = ?`, tenantID, userID); err != nil {
		return nil, err
	}
	var left int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM user_tenant_binding WHERE user_id = ?`, userID).Scan(&left); err != nil {
		return nil, err
	}
	if left == 0 {
		if _, err := tx.Exec(`DELETE FROM email_verify_token WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM password_reset_token WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM notify_inbox WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM notify_delivery WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM admin_user_role WHERE user_id = ?`, userID); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(`DELETE FROM admin_user WHERE id = ?`, userID); err != nil {
			return nil, err
		}
	} else if _, err := tx.Exec(`
		DELETE ur FROM admin_user_role ur
		JOIN admin_role r ON r.id = ur.role_id
		WHERE ur.user_id = ? AND r.code = 'tenant_user'`, userID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return hashes, nil
}

func (s *Store) GetMember(tenantID, userID int64) (MemberRow, error) {
	row := s.DB.QueryRow(memberSelect+` WHERE b.tenant_id = ? AND b.user_id = ?`, tenantID, userID)
	return scanMember(row, tenantID)
}

func scanMember(sc scanner, tenantID int64) (MemberRow, error) {
	var m MemberRow
	var must, frozen, live int
	var limit, action, bstatus, spent string
	err := sc.Scan(
		&m.UserID, &m.Email, &m.DisplayName, &m.Phone, &m.EmailStatus, &m.RoleCode, &m.Status, &m.CreatedAt,
		&must, &m.BudgetID, &limit, &action, &bstatus, &spent, &m.MonthTokens, &m.MonthRequests, &frozen, &live)
	if err != nil {
		return MemberRow{}, err
	}
	m.MustChangePassword = must == 1
	m.FrozenKeys = frozen
	m.LiveKeys = live
	if m.BudgetID > 0 {
		m.BudgetLimit = strings.TrimSpace(limit)
		m.BudgetAction = action
		m.BudgetStatus = bstatus
		m.BudgetSpent = strings.TrimSpace(spent)
	}
	finishMember(&m, tenantID)
	return m, nil
}

func finishMember(m *MemberRow, tenantID int64) {
	m.TenantID = tenantID
	m.AccountKind = AccountKind(m.RoleCode)
}

func (s *Store) CreateInvite(tenantID int64, email, codeHash string, expire time.Time) error {
	_, err := s.InsertInvite(InviteDraft{TenantID: tenantID, Email: email, CodeHash: codeHash, Expire: expire})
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

// LatestKYCBySubject returns the newest personal or enterprise application.
// The two subjects stay independent: a later enterprise filing must not hide an earlier personal result.
func (s *Store) LatestKYCBySubject(tenantID int64, subject string) (KYCRecord, error) {
	row := s.DB.QueryRow(`
		SELECT `+kycColumns+`
		FROM kyc_record WHERE tenant_id = ? AND subject = ? ORDER BY id DESC LIMIT 1`, tenantID, subject)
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

// KYCBacklog counts KYC applications waiting for a reviewer (submitted or
// reviewing). Overdue is how many of them were created before the cut-off, and
// Oldest is the creation time of the longest-waiting one (zero when none wait).
type KYCBacklog struct {
	Open    int
	Overdue int
	Oldest  time.Time
}

func (s *Store) KYCBacklog(overdueBefore time.Time) (KYCBacklog, error) {
	var out KYCBacklog
	var oldest sql.NullTime
	err := s.DB.QueryRow(`
		SELECT COUNT(*), IFNULL(SUM(created_at < ?), 0), MIN(created_at)
		FROM kyc_record WHERE status IN ('submitted', 'reviewing')`, overdueBefore).Scan(&out.Open, &out.Overdue, &oldest)
	if err != nil {
		return KYCBacklog{}, err
	}
	if oldest.Valid {
		out.Oldest = oldest.Time
	}
	return out, nil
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
	IFNULL(verify_method, ''), status, IFNULL(reject_reason, ''), verified_at, created_at,
	IFNULL(credit_code, ''), IFNULL(legal_id_hash, ''), IFNULL(legal_id_mask, ''), IFNULL(face_certify_id, '')`

func scanKYC(sc interface{ Scan(dest ...any) error }) (KYCRecord, error) {
	var r KYCRecord
	var verified sql.NullTime
	if err := sc.Scan(
		&r.ID, &r.TenantID, &r.UserID, &r.Subject, &r.IDType, &r.IDMask, &r.DocObjectKey,
		&r.CompanyName, &r.LegalPerson, &r.ApplicantRole, &r.LicenseObjectKey, &r.AuthObjectKey,
		&r.VerifyMethod, &r.Status, &r.RejectReason, &verified, &r.CreatedAt,
		&r.CreditCode, &r.LegalIDHash, &r.LegalIDMask, &r.FaceCertifyID,
	); err != nil {
		return KYCRecord{}, err
	}
	if verified.Valid {
		t := verified.Time
		r.VerifiedAt = &t
	}
	return r, nil
}
