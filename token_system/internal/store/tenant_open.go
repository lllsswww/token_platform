package store

import (
	"database/sql"
	"errors"
	"strings"

	"token_system/internal/auth"
)

var ErrOwnerExists = errors.New("tenant owner exists")
var ErrTenantKind = errors.New("tenant kind")
var ErrPhoneRequired = errors.New("phone required")
var ErrOwnerContact = errors.New("owner contact required")

// TenantOwner is the main login of a tenant: individual on a personal tenant,
// tenant_admin on an enterprise tenant. A sub-account is not an owner.
type TenantOwner struct {
	UserID      int64  `json:"user_id"`
	RoleCode    string `json:"role_code"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
	Phone       string `json:"phone,omitempty"`
}

// TenantCustomer says whether this tenant row is a customer.
// Opened is true only when a main login is active and a wallet row exists.
type TenantCustomer struct {
	MemberCount  int          `json:"member_count"`
	AccountReady bool         `json:"account_ready"`
	LoginReady   bool         `json:"login_ready"`
	Opened       bool         `json:"opened"`
	Owner        *TenantOwner `json:"owner,omitempty"`
}

// CustomerOpen is a control-plane open: one tenant, its main login, and its wallet.
type CustomerOpen struct {
	TenantName         string
	Kind               string
	BillingCycle       string
	MeteringWindow     string
	SettlementCurrency string
	DisplayName        string
	Email              string
	Phone              string
	PasswordHash       string
}

// PortalMainRole is the main-login role for a tenant kind.
// Personal tenants take individual. Enterprise tenants take tenant_admin.
func PortalMainRole(kind string) (string, error) {
	switch strings.TrimSpace(kind) {
	case TenantPersonal:
		return "individual", nil
	case TenantEnterprise:
		return "tenant_admin", nil
	default:
		return "", ErrTenantKind
	}
}

func (c *TenantCustomer) finish() {
	if c.Owner != nil && c.Owner.UserID > 0 && (c.Owner.RoleCode == "individual" || c.Owner.RoleCode == "tenant_admin") {
		c.LoginReady = true
	} else {
		c.LoginReady = false
		c.Owner = nil
	}
	c.Opened = c.LoginReady && c.AccountReady
}

// applyTenantFact folds one facts-query row. A tenant_admin owner wins over individual.
func applyTenantFact(dst map[int64]TenantCustomer, id int64, members int, accounts int, owner *TenantOwner) {
	cur := dst[id]
	cur.MemberCount = members
	cur.AccountReady = accounts > 0
	if owner != nil && owner.UserID > 0 {
		if cur.Owner == nil || (owner.RoleCode == "tenant_admin" && cur.Owner.RoleCode != "tenant_admin") {
			cur.Owner = owner
		}
	}
	cur.finish()
	dst[id] = cur
}

// TenantCustomerFacts loads owner, member count, and wallet presence for the given tenants.
func (s *Store) TenantCustomerFacts(ids []int64) (map[int64]TenantCustomer, error) {
	out := map[int64]TenantCustomer{}
	if s == nil || s.DB == nil {
		return out, nil
	}
	seen := map[int64]struct{}{}
	clean := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
		out[id] = TenantCustomer{}
	}
	if len(clean) == 0 {
		return out, nil
	}
	placeholders := strings.Repeat("?,", len(clean))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, len(clean))
	for i, id := range clean {
		args[i] = id
	}
	rows, err := s.DB.Query(`
		SELECT t.id,
		       (SELECT COUNT(*) FROM user_tenant_binding b WHERE b.tenant_id = t.id AND b.status = 'active'),
		       (SELECT COUNT(*) FROM accounts a WHERE a.tenant_id = t.id),
		       IFNULL(u.id, 0), IFNULL(b.role_code, ''), IFNULL(u.name, ''),
		       IFNULL(u.display_name, ''), IFNULL(u.email, ''), IFNULL(u.phone, '')
		FROM tenant t
		LEFT JOIN user_tenant_binding b
		  ON b.tenant_id = t.id AND b.status = 'active' AND b.role_code IN ('individual', 'tenant_admin')
		LEFT JOIN admin_user u ON u.id = b.user_id
		WHERE t.id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var members, accounts int
		var owner TenantOwner
		if err := rows.Scan(&id, &members, &accounts, &owner.UserID, &owner.RoleCode, &owner.Name, &owner.DisplayName, &owner.Email, &owner.Phone); err != nil {
			return nil, err
		}
		var ptr *TenantOwner
		if owner.UserID > 0 {
			copyOwner := owner
			ptr = &copyOwner
		}
		applyTenantFact(out, id, members, accounts, ptr)
	}
	return out, rows.Err()
}

// OpenCustomer creates a tenant, its main login, and its wallet in one transaction.
func (s *Store) OpenCustomer(in CustomerOpen) (CustomerRegistered, error) {
	in, err := normalizeCustomerOpen(in)
	if err != nil {
		return CustomerRegistered{}, err
	}
	if in.Kind == TenantPersonal && in.Email != "" {
		hit, err := s.emailOnVerifiedDomain(in.Email)
		if err != nil {
			return CustomerRegistered{}, err
		}
		if hit {
			return CustomerRegistered{}, ErrEnterpriseEmail
		}
	}
	role, err := PortalMainRole(in.Kind)
	if err != nil {
		return CustomerRegistered{}, err
	}
	if in.Kind == TenantPersonal {
		in.DisplayName = in.TenantName
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return CustomerRegistered{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := ownerTaken(tx, in.Email, in.Phone, ownerLoginName(in.Email, in.Phone)); err != nil {
		return CustomerRegistered{}, err
	}
	res, err := tx.Exec(`
		INSERT INTO tenant (name, status, billing_cycle, metering_window, settlement_currency, billing_mode, kind, kyc_status)
		VALUES (?, 'active', ?, ?, ?, 'prepaid', ?, 'none')`,
		in.TenantName, in.BillingCycle, in.MeteringWindow, in.SettlementCurrency, in.Kind)
	if err != nil {
		return CustomerRegistered{}, err
	}
	tenantID, err := res.LastInsertId()
	if err != nil {
		return CustomerRegistered{}, err
	}
	userID, err := insertMainLogin(tx, in, role)
	if err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, ?, 1, 'active')`, userID, tenantID, role); err != nil {
		return CustomerRegistered{}, err
	}
	if err := insertAccountTx(tx, tenantID, in.SettlementCurrency, false); err != nil {
		return CustomerRegistered{}, err
	}
	if err := tx.Commit(); err != nil {
		return CustomerRegistered{}, err
	}
	return CustomerRegistered{UserID: userID, TenantID: tenantID}, nil
}

// AttachTenantOwner adds the missing main login to a tenant that does not have one,
// and makes sure the wallet row exists. The role follows the tenant kind.
func (s *Store) AttachTenantOwner(tenantID int64, in CustomerOpen) (CustomerRegistered, error) {
	if tenantID <= 0 {
		return CustomerRegistered{}, sql.ErrNoRows
	}
	in.Kind = ""
	in, err := normalizeCustomerOpen(in)
	if err != nil && !errors.Is(err, ErrTenantKind) {
		return CustomerRegistered{}, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return CustomerRegistered{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var kind, currency string
	err = tx.QueryRow(`SELECT IFNULL(kind, 'enterprise'), IFNULL(settlement_currency, 'CNY') FROM tenant WHERE id = ? FOR UPDATE`, tenantID).Scan(&kind, &currency)
	if err != nil {
		return CustomerRegistered{}, err
	}
	if kind == "" {
		kind = TenantEnterprise
	}
	role, err := PortalMainRole(kind)
	if err != nil {
		return CustomerRegistered{}, err
	}
	in.Kind = kind
	if kind == TenantPersonal && in.Phone == "" {
		return CustomerRegistered{}, ErrPhoneRequired
	}
	if in.Email == "" && in.Phone == "" {
		return CustomerRegistered{}, ErrOwnerContact
	}
	if kind == TenantPersonal && in.Email != "" {
		hit, err := s.emailOnVerifiedDomain(in.Email)
		if err != nil {
			return CustomerRegistered{}, err
		}
		if hit {
			return CustomerRegistered{}, ErrEnterpriseEmail
		}
	}
	var mains, members int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM user_tenant_binding
		WHERE tenant_id = ? AND status = 'active' AND role_code IN ('individual', 'tenant_admin')`, tenantID).Scan(&mains); err != nil {
		return CustomerRegistered{}, err
	}
	if mains > 0 {
		return CustomerRegistered{}, ErrOwnerExists
	}
	if role == "individual" {
		if err := tx.QueryRow(`
			SELECT COUNT(*) FROM user_tenant_binding WHERE tenant_id = ? AND status = 'active'`, tenantID).Scan(&members); err != nil {
			return CustomerRegistered{}, err
		}
		if members > 0 {
			return CustomerRegistered{}, ErrMixedIdentity
		}
	}
	if err := ownerTaken(tx, in.Email, in.Phone, ownerLoginName(in.Email, in.Phone)); err != nil {
		return CustomerRegistered{}, err
	}
	if kind == TenantPersonal {
		if _, err := tx.Exec(`UPDATE tenant SET name = ? WHERE id = ?`, in.DisplayName, tenantID); err != nil {
			return CustomerRegistered{}, err
		}
	}
	userID, err := insertMainLogin(tx, in, role)
	if err != nil {
		return CustomerRegistered{}, err
	}
	if _, err := tx.Exec(`
		INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default, status)
		VALUES (?, ?, ?, 1, 'active')`, userID, tenantID, role); err != nil {
		return CustomerRegistered{}, err
	}
	if err := insertAccountTx(tx, tenantID, currency, true); err != nil {
		return CustomerRegistered{}, err
	}
	if err := tx.Commit(); err != nil {
		return CustomerRegistered{}, err
	}
	return CustomerRegistered{UserID: userID, TenantID: tenantID}, nil
}

// EnsureTenantAccountRow inserts the wallet row when it is missing.
func (s *Store) EnsureTenantAccountRow(tenantID int64) error {
	if tenantID <= 0 {
		return sql.ErrNoRows
	}
	var currency string
	err := s.DB.QueryRow(`SELECT IFNULL(settlement_currency, 'CNY') FROM tenant WHERE id = ?`, tenantID).Scan(&currency)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertAccountTx(tx, tenantID, currency, true); err != nil {
		return err
	}
	return tx.Commit()
}

func normalizeCustomerOpen(in CustomerOpen) (CustomerOpen, error) {
	in.TenantName = strings.TrimSpace(in.TenantName)
	if in.TenantName == "" && in.Kind != "" {
		return CustomerOpen{}, errors.New("name is required")
	}
	in.Kind = strings.TrimSpace(in.Kind)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Phone = strings.TrimSpace(in.Phone)
	if in.Phone != "" {
		phone, err := auth.NormalizePhone(in.Phone)
		if err != nil {
			return CustomerOpen{}, err
		}
		in.Phone = phone
	}
	if in.Email != "" {
		if _, err := normalizeOwnerEmail(in.Email); err != nil {
			return CustomerOpen{}, err
		}
	}
	name, err := NormalizeDisplayName(in.DisplayName)
	if err != nil {
		return CustomerOpen{}, err
	}
	if name == "" {
		return CustomerOpen{}, ErrDisplayName
	}
	in.DisplayName = name
	if strings.TrimSpace(in.PasswordHash) == "" {
		return CustomerOpen{}, errors.New("password required")
	}
	if in.Kind != "" {
		if _, err := PortalMainRole(in.Kind); err != nil {
			return CustomerOpen{}, err
		}
		if in.Kind == TenantPersonal && in.Phone == "" {
			return CustomerOpen{}, ErrPhoneRequired
		}
		if in.Email == "" && in.Phone == "" {
			return CustomerOpen{}, ErrOwnerContact
		}
	}
	in.BillingCycle = NormalizeBillingCycle(in.BillingCycle)
	in.MeteringWindow = NormalizeMeteringWindow(in.MeteringWindow)
	in.SettlementCurrency = strings.ToUpper(strings.TrimSpace(in.SettlementCurrency))
	if in.SettlementCurrency == "" {
		in.SettlementCurrency = "CNY"
	}
	return in, nil
}

func normalizeOwnerEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) < 6 || len(email) > 128 || strings.ContainsAny(email, " \t") {
		return "", errors.New("invalid email")
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") {
		return "", errors.New("invalid email")
	}
	return email, nil
}

func ownerLoginName(email, phone string) string {
	if phone != "" {
		return phone
	}
	return email
}

func ownerTaken(tx *sql.Tx, email, phone, login string) error {
	var n int
	if login != "" {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE name = ?`, login).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			if phone != "" && login == phone {
				return ErrPhoneTaken
			}
			if email != "" && login == email {
				return ErrEmailTaken
			}
			return ErrDuplicate
		}
	}
	if email != "" {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE email = ?`, email).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrEmailTaken
		}
	}
	if phone != "" {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM admin_user WHERE phone = ?`, phone).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrPhoneTaken
		}
	}
	return nil
}

func insertMainLogin(tx *sql.Tx, in CustomerOpen, role string) (int64, error) {
	var roleID int64
	if err := tx.QueryRow(`SELECT id FROM admin_role WHERE code = ? AND status = 'active'`, role).Scan(&roleID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrPortalRole
		}
		return 0, err
	}
	login := ownerLoginName(in.Email, in.Phone)
	emailStatus := "verified"
	if in.Email == "" {
		emailStatus = "unbound"
	}
	res, err := tx.Exec(`
		INSERT INTO admin_user (name, password_hash, status, email, email_status, phone, display_name, must_change_password)
		VALUES (?, ?, 'active', ?, ?, ?, ?, 1)`,
		login, in.PasswordHash, nullIfEmpty(in.Email), emailStatus, nullIfEmpty(in.Phone), in.DisplayName)
	if err != nil {
		if isDupErr(err) {
			if in.Phone != "" {
				return 0, ErrPhoneTaken
			}
			return 0, ErrEmailTaken
		}
		return 0, err
	}
	userID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_user_role (user_id, role_id) VALUES (?, ?)`, userID, roleID); err != nil {
		return 0, err
	}
	return userID, nil
}

func insertAccountTx(tx *sql.Tx, tenantID int64, currency string, ignore bool) error {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = "CNY"
	}
	stmt := `INSERT INTO accounts (tenant_id, currency, available_credit, frozen_credit, status, version) VALUES (?, ?, 0, 0, 'active', 0)`
	if ignore {
		stmt = `INSERT IGNORE INTO accounts (tenant_id, currency, available_credit, frozen_credit, status, version) VALUES (?, ?, 0, 0, 'active', 0)`
	}
	_, err := tx.Exec(stmt, tenantID, cur)
	return err
}
