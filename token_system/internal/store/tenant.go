package store

import (
	"database/sql"
	"strings"
	"time"
)

const (
	TenantActive      = "active"
	TenantGracePeriod = "grace_period"
	TenantSuspended   = "suspended"
	TenantPrepaid     = "prepaid"
	TenantPostpay     = "postpay"
	ReasonManual      = "manual"
	ReasonArrears     = "arrears"
	TenantEnterprise  = "enterprise"
	TenantPersonal    = "personal"
	FailChargeWaive   = "waive"
	FailChargeInput   = "input_only"
	KYCNone           = "none"
	KYCVerified       = "verified"
)

type Tenant struct {
	ID                 int64      `json:"id"`
	Name               string     `json:"name"`
	Status             string     `json:"status"`
	BillingCycle       string     `json:"billing_cycle"`
	MeteringWindow     string     `json:"metering_window"`
	SettlementCurrency string     `json:"settlement_currency"`
	BillingMode        string     `json:"billing_mode"`
	Kind               string     `json:"kind"`
	KYCStatus          string     `json:"kyc_status"`
	FailChargePolicy   string     `json:"fail_charge_policy"`
	GraceDays          *int       `json:"grace_days,omitempty"`
	GraceUntil         *time.Time `json:"grace_until,omitempty"`
	StatusReason       string     `json:"status_reason,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

const tenantSelect = `
	SELECT id, name, status, billing_cycle, IFNULL(metering_window, 'hourly'), settlement_currency,
	       IFNULL(billing_mode, 'prepaid'), grace_days, grace_until, IFNULL(status_reason, ''),
	       created_at, updated_at, IFNULL(kind, 'enterprise'), IFNULL(kyc_status, 'none'),
	       IFNULL(fail_charge_policy, 'waive')
	FROM tenant`

func (s *Store) ListTenants() ([]Tenant, error) {
	rows, err := s.DB.Query(tenantSelect + ` ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Tenant, 0)
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetTenant(id int64) (Tenant, error) {
	return scanTenant(s.DB.QueryRow(tenantSelect+` WHERE id = ?`, id))
}

func NormalizeBillingCycle(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minutely", "minute", "min", "minutes", "hourly", "hour", "hours":
		return "daily"
	case "daily", "day":
		return "daily"
	case "weekly", "week":
		return "weekly"
	case "quarterly", "quarter", "q":
		return "quarterly"
	case "yearly", "annual", "annually", "year":
		return "yearly"
	default:
		return "monthly"
	}
}

func NormalizeMeteringWindow(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minutely", "minute", "min", "minutes":
		return "minutely"
	default:
		return "hourly"
	}
}

func ParseLegacyCycle(s string) (invoice, window string) {
	raw := strings.ToLower(strings.TrimSpace(s))
	switch raw {
	case "minutely", "minute", "min", "minutes":
		return "daily", "minutely"
	case "hourly", "hour", "hours":
		return "daily", "hourly"
	default:
		return NormalizeBillingCycle(raw), ""
	}
}

func (s *Store) CreateTenant(t Tenant) (int64, error) {
	cycle := NormalizeBillingCycle(t.BillingCycle)
	window := NormalizeMeteringWindow(t.MeteringWindow)
	cur := t.SettlementCurrency
	if cur == "" {
		cur = "CNY"
	}
	mode := NormalizeBillingMode(t.BillingMode)
	status := TenantActive
	res, err := s.DB.Exec(`
		INSERT INTO tenant (name, status, billing_cycle, metering_window, settlement_currency, billing_mode)
		VALUES (?, ?, ?, ?, ?, ?)`, t.Name, status, cycle, window, cur, mode)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateTenant(t Tenant) error {
	cycle := NormalizeBillingCycle(t.BillingCycle)
	window := NormalizeMeteringWindow(t.MeteringWindow)
	cur := t.SettlementCurrency
	if cur == "" {
		cur = "CNY"
	}
	_, err := s.DB.Exec(`
		UPDATE tenant SET name = ?, billing_cycle = ?, metering_window = ?, settlement_currency = ? WHERE id = ?`,
		t.Name, cycle, window, cur, t.ID)
	if err != nil {
		return err
	}
	var kind string
	if err := s.DB.QueryRow(`SELECT IFNULL(kind, 'enterprise') FROM tenant WHERE id = ?`, t.ID).Scan(&kind); err != nil {
		return err
	}
	if kind == TenantPersonal {
		if _, err := s.DB.Exec(`
			UPDATE admin_user u
			JOIN user_tenant_binding b ON b.user_id = u.id
			SET u.display_name = ?
			WHERE b.tenant_id = ? AND b.role_code = 'individual' AND b.status = 'active'`, t.Name, t.ID); err != nil {
			return err
		}
	}
	_, err = s.GetTenant(t.ID)
	return err
}

func (s *Store) TenantMeteringWindow(tenantID int64) string {
	if s == nil || s.DB == nil || tenantID <= 0 {
		return "hourly"
	}
	var w sql.NullString
	if err := s.DB.QueryRow(`SELECT IFNULL(metering_window, 'hourly') FROM tenant WHERE id = ?`, tenantID).Scan(&w); err != nil {
		return "hourly"
	}
	return NormalizeMeteringWindow(w.String)
}

func (s *Store) SetTenantStatus(id int64, status, reason string, graceUntil *time.Time) error {
	status = NormalizeTenantStatus(status)
	if status == "" {
		status = TenantActive
	}
	var until any
	if graceUntil != nil && !graceUntil.IsZero() {
		until = *graceUntil
	}
	var reasonArg any
	if reason != "" {
		reasonArg = reason
	}
	_, err := s.DB.Exec(`
		UPDATE tenant SET status = ?, status_reason = ?, grace_until = ? WHERE id = ?`,
		status, reasonArg, until, id)
	return err
}

func (s *Store) UpdateTenantBilling(id int64, mode string, graceDays *int, failPolicy string) error {
	mode = NormalizeBillingMode(mode)
	failPolicy = NormalizeFailChargePolicy(failPolicy)
	var days any
	if graceDays != nil {
		days = *graceDays
	}
	_, err := s.DB.Exec(`UPDATE tenant SET billing_mode = ?, grace_days = ?, fail_charge_policy = ? WHERE id = ?`, mode, days, failPolicy, id)
	return err
}

func NormalizeFailChargePolicy(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case FailChargeInput, "input", "input-only":
		return FailChargeInput
	default:
		return FailChargeWaive
	}
}

func scanTenant(sc interface{ Scan(dest ...any) error }) (Tenant, error) {
	var t Tenant
	var days sql.NullInt64
	var until sql.NullTime
	err := sc.Scan(&t.ID, &t.Name, &t.Status, &t.BillingCycle, &t.MeteringWindow, &t.SettlementCurrency,
		&t.BillingMode, &days, &until, &t.StatusReason, &t.CreatedAt, &t.UpdatedAt, &t.Kind, &t.KYCStatus, &t.FailChargePolicy)
	if err != nil {
		return Tenant{}, err
	}
	if t.Kind == "" {
		t.Kind = TenantEnterprise
	}
	if t.KYCStatus == "" {
		t.KYCStatus = KYCNone
	}
	t.FailChargePolicy = NormalizeFailChargePolicy(t.FailChargePolicy)
	t.Status = NormalizeTenantStatus(t.Status)
	t.BillingMode = NormalizeBillingMode(t.BillingMode)
	t.BillingCycle = NormalizeBillingCycle(t.BillingCycle)
	t.MeteringWindow = NormalizeMeteringWindow(t.MeteringWindow)
	if days.Valid {
		n := int(days.Int64)
		t.GraceDays = &n
	}
	if until.Valid {
		u := until.Time
		t.GraceUntil = &u
	}
	return t, nil
}

func NormalizeTenantStatus(s string) string {
	switch s {
	case TenantGracePeriod:
		return TenantGracePeriod
	case TenantSuspended, "disabled":
		return TenantSuspended
	case "data_retention":
		return "data_retention"
	case "archived":
		return "archived"
	default:
		return TenantActive
	}
}

func NormalizeBillingMode(s string) string {
	if s == TenantPostpay {
		return TenantPostpay
	}
	return TenantPrepaid
}

func TenantAdmitted(status string) bool {
	switch NormalizeTenantStatus(status) {
	case TenantActive, TenantGracePeriod:
		return true
	default:
		return false
	}
}
