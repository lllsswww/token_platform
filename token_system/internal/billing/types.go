package billing

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

const (
	AccountActive    = "active"
	AccountSuspended = "suspended"

	HoldActive   = "ACTIVE"
	HoldReleased = "RELEASED"
	HoldExpired  = "EXPIRED"

	LedgerHold         = "HOLD"
	LedgerCharge       = "CHARGE"
	LedgerGiftCharge   = "GIFT_CHARGE"
	LedgerBundleCharge = "BUNDLE_CHARGE"
	LedgerRelease      = "RELEASE"
	LedgerTopup        = "TOPUP"
	LedgerRefund       = "REFUND"

	WalletGift    = "gift"
	WalletBundle  = "bundle"
	WalletActive  = "active"
	WalletExpired = "expired"

	LedgerConfirmed   = "confirmed"
	LedgerCompensated = "compensated"

	PriceDraft     = "draft"
	PricePublished = "published"
	PriceRetired   = "retired"

	AnomalyPending = "pending"

	DefaultCurrency = "CNY"
	TestTopupMemo   = "test_topup"
)

var (
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrCreditLimitExceeded = errors.New("credit limit exceeded")
	ErrBudgetExceeded      = errors.New("spend budget exceeded")
	ErrPriceUnavailable    = errors.New("price unavailable")
	ErrAccountSuspended    = errors.New("account suspended")
	ErrHoldNotFound        = errors.New("hold not found")
	ErrNotDraft            = errors.New("only draft price plans can be edited")
	ErrAlreadyPublished    = errors.New("published price plans are append-only")
	ErrNotPublished        = errors.New("only published price plans can be retired")
	ErrNotRetired          = errors.New("only retired price plans can be restored")
	ErrInvalidAmount       = errors.New("invalid amount")
	ErrInvalidModel        = errors.New("public_model is required")
	ErrInvalidRules        = errors.New("invalid price rules")
	ErrInvalidFX           = errors.New("invalid exchange rate")
	ErrInvalidWindow       = errors.New("价格有效期不合法")
	ErrTestTopupDisabled   = errors.New("test topup is disabled; use recharge")
)

type Account struct {
	AccountID       int64           `json:"account_id"`
	TenantID        int64           `json:"tenant_id"`
	TenantName      string          `json:"tenant_name,omitempty"`
	Currency        string          `json:"currency"`
	AvailableCredit decimal.Decimal `json:"-"`
	FrozenCredit    decimal.Decimal `json:"-"`
	CreditLimit     decimal.Decimal `json:"-"`
	HasCreditLimit  bool            `json:"-"`
	BillingMode     string          `json:"billing_mode,omitempty"`
	Status          string          `json:"status"`
	Version         int64           `json:"version"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type AccountDTO struct {
	AccountID       int64  `json:"account_id"`
	TenantID        int64  `json:"tenant_id"`
	TenantName      string `json:"tenant_name,omitempty"`
	Currency        string `json:"currency"`
	AvailableCredit string `json:"available_credit"`
	FrozenCredit    string `json:"frozen_credit"`
	Spendable       string `json:"spendable"`
	CreditLimit     string `json:"credit_limit,omitempty"`
	BillingMode     string `json:"billing_mode,omitempty"`
	Status          string `json:"status"`
	Version         int64  `json:"version"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

func (a Account) Spendable() decimal.Decimal {
	return a.AvailableCredit.Sub(a.FrozenCredit)
}

func (a Account) ToDTO() AccountDTO {
	dto := AccountDTO{
		AccountID:       a.AccountID,
		TenantID:        a.TenantID,
		TenantName:      a.TenantName,
		Currency:        a.Currency,
		AvailableCredit: moneyString(a.AvailableCredit),
		FrozenCredit:    moneyString(a.FrozenCredit),
		Spendable:       moneyString(a.Spendable()),
		Status:          a.Status,
		Version:         a.Version,
		CreatedAt:       a.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:       a.UpdatedAt.Format(time.RFC3339Nano),
		BillingMode:     a.BillingMode,
		CreditLimit:     moneyString(a.CreditLimit),
	}
	return dto
}

type Hold struct {
	HoldID         string
	AccountID      int64
	TenantID       int64
	TokenID        int64
	RequestID      string
	Model          string
	PricePlanID    int64
	ExchangeRateID int64
	CostEst        decimal.Decimal
	GiftReserved   decimal.Decimal
	CostReal       decimal.Decimal
	HasReal        bool
	Status         string
	ExpireAt       time.Time
	CreatedAt      time.Time
}

type HoldDTO struct {
	HoldID     string `json:"hold_id"`
	AccountID  int64  `json:"account_id"`
	TenantID   int64  `json:"tenant_id"`
	TenantName string `json:"tenant_name,omitempty"`
	RequestID  string `json:"request_id"`
	Model      string `json:"model,omitempty"`
	CostEst    string `json:"cost_est"`
	CostReal   string `json:"cost_real,omitempty"`
	Status     string `json:"status"`
	ExpireAt   string `json:"expire_at"`
	CreatedAt  string `json:"created_at"`
}

func (h Hold) ToDTO() HoldDTO {
	dto := HoldDTO{
		HoldID:    h.HoldID,
		AccountID: h.AccountID,
		TenantID:  h.TenantID,
		RequestID: h.RequestID,
		Model:     h.Model,
		CostEst:   moneyString(h.CostEst),
		Status:    h.Status,
		ExpireAt:  h.ExpireAt.Format(time.RFC3339Nano),
		CreatedAt: h.CreatedAt.Format(time.RFC3339Nano),
	}
	if h.HasReal {
		dto.CostReal = moneyString(h.CostReal)
	}
	return dto
}

type Ledger struct {
	ID           int64
	AccountID    int64
	TenantID     int64
	RequestID    string
	HoldID       string
	Type         string
	Amount       decimal.Decimal
	Currency     string
	InputTokens  int64
	OutputTokens int64
	PriceVersion int
	PricePlanID  int64
	RatingDetail json.RawMessage
	Status       string
	CreatedAt    time.Time
}

type LedgerDTO struct {
	ID           int64           `json:"id"`
	AccountID    int64           `json:"account_id"`
	TenantID     int64           `json:"tenant_id"`
	TenantName   string          `json:"tenant_name,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	HoldID       string          `json:"hold_id,omitempty"`
	Type         string          `json:"type"`
	Amount       string          `json:"amount"`
	Currency     string          `json:"currency"`
	InputTokens  int64           `json:"input_tokens"`
	OutputTokens int64           `json:"output_tokens"`
	PriceVersion int             `json:"price_version,omitempty"`
	PricePlanID  int64           `json:"price_plan_id,omitempty"`
	RatingDetail json.RawMessage `json:"rating_detail,omitempty"`
	Status       string          `json:"status"`
	CreatedAt    string          `json:"created_at"`
}

func (l Ledger) ToDTO() LedgerDTO {
	return LedgerDTO{
		ID:           l.ID,
		AccountID:    l.AccountID,
		TenantID:     l.TenantID,
		RequestID:    l.RequestID,
		HoldID:       l.HoldID,
		Type:         l.Type,
		Amount:       moneyString(l.Amount),
		Currency:     l.Currency,
		InputTokens:  l.InputTokens,
		OutputTokens: l.OutputTokens,
		PriceVersion: l.PriceVersion,
		PricePlanID:  l.PricePlanID,
		RatingDetail: l.RatingDetail,
		Status:       l.Status,
		CreatedAt:    l.CreatedAt.Format(time.RFC3339Nano),
	}
}

type PricePlan struct {
	ID            int64
	PublicModel   string
	SKUCode       string
	TenantID      int64
	Currency      string
	InputPrice    decimal.Decimal
	OutputPrice   decimal.Decimal
	UnitPrice     decimal.Decimal
	HasUnit       bool
	BillUnit      string
	Rules         json.RawMessage
	Version       int
	Status        string
	EffectiveFrom time.Time
	HasEffective  bool
	// EffectiveTo ends the validity window (exclusive). Unset means the price
	// stays in force until it is retired or a newer version takes over.
	EffectiveTo    time.Time
	HasEffectiveTo bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// InForce reports whether the plan prices requests made at `at`: published,
// started, and not past its optional end.
func (p PricePlan) InForce(at time.Time) bool {
	if p.Status != PricePublished || !p.HasEffective || p.EffectiveFrom.After(at) {
		return false
	}
	return !p.PastEnd(at)
}

// PastEnd reports whether the validity window has closed at `at`.
func (p PricePlan) PastEnd(at time.Time) bool {
	return p.HasEffectiveTo && !p.EffectiveTo.After(at)
}

type PricePlanDTO struct {
	ID            int64           `json:"id"`
	PublicModel   string          `json:"public_model"`
	SKUCode       string          `json:"sku_code,omitempty"`
	TenantID      int64           `json:"tenant_id,omitempty"`
	Currency      string          `json:"currency"`
	Rules         json.RawMessage `json:"rules,omitempty"`
	InputPrice    string          `json:"input_price"`
	OutputPrice   string          `json:"output_price"`
	UnitPrice     string          `json:"unit_price,omitempty"`
	BillUnit      string          `json:"bill_unit,omitempty"`
	Version       int             `json:"version"`
	Status        string          `json:"status"`
	EffectiveFrom string          `json:"effective_from,omitempty"`
	EffectiveTo   string          `json:"effective_to,omitempty"`
	CreatedAt     string          `json:"created_at"`
	UpdatedAt     string          `json:"updated_at"`
}

func (p PricePlan) ToDTO() PricePlanDTO {
	dto := PricePlanDTO{
		ID:          p.ID,
		PublicModel: p.PublicModel,
		SKUCode:     p.SKUCode,
		TenantID:    p.TenantID,
		Currency:    p.Currency,
		Rules:       p.Rules,
		InputPrice:  moneyString(p.InputPrice),
		OutputPrice: moneyString(p.OutputPrice),
		Version:     p.Version,
		Status:      p.Status,
		CreatedAt:   p.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:   p.UpdatedAt.Format(time.RFC3339Nano),
	}
	if p.HasUnit {
		dto.UnitPrice = moneyString(p.UnitPrice)
	}
	dto.BillUnit = p.BillUnit
	if p.HasEffective {
		dto.EffectiveFrom = p.EffectiveFrom.Format(time.RFC3339Nano)
	}
	if p.HasEffectiveTo {
		dto.EffectiveTo = p.EffectiveTo.Format(time.RFC3339Nano)
	}
	return dto
}

func (p PricePlan) Snapshot() PriceSnapshot {
	return PriceSnapshot{
		ID:          p.ID,
		PublicModel: p.PublicModel,
		Currency:    p.Currency,
		InputPrice:  p.InputPrice,
		OutputPrice: p.OutputPrice,
		Version:     p.Version,
		TenantID:    p.TenantID,
		Rules:       p.Rules,
	}
}

type ExchangeRate struct {
	ID            int64
	FromCCY       string
	ToCCY         string
	Rate          decimal.Decimal
	EffectiveFrom time.Time
	Source        string
	Status        string
	CreatedAt     time.Time
}

type ExchangeRateDTO struct {
	ID            int64  `json:"id"`
	FromCCY       string `json:"from_ccy"`
	ToCCY         string `json:"to_ccy"`
	Rate          string `json:"rate"`
	EffectiveFrom string `json:"effective_from"`
	Source        string `json:"source,omitempty"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
}

func (e ExchangeRate) ToDTO() ExchangeRateDTO {
	return ExchangeRateDTO{
		ID:            e.ID,
		FromCCY:       e.FromCCY,
		ToCCY:         e.ToCCY,
		Rate:          moneyString(e.Rate),
		EffectiveFrom: e.EffectiveFrom.Format(time.RFC3339Nano),
		Source:        e.Source,
		Status:        e.Status,
		CreatedAt:     e.CreatedAt.Format(time.RFC3339Nano),
	}
}

type RatingProfile struct {
	BillingCycle       string
	SettlementCurrency string
	Timezone           string
}

type Anomaly struct {
	ID        int64           `json:"id"`
	RequestID string          `json:"request_id"`
	HoldID    string          `json:"hold_id"`
	TenantID  int64           `json:"tenant_id"`
	CostEst   decimal.Decimal `json:"-"`
	CostReal  decimal.Decimal `json:"-"`
	Gap       decimal.Decimal `json:"-"`
	Status    string          `json:"status"`
	CreatedAt time.Time       `json:"created_at"`
}

type AnomalyDTO struct {
	ID        int64  `json:"id"`
	RequestID string `json:"request_id"`
	HoldID    string `json:"hold_id"`
	TenantID  int64  `json:"tenant_id"`
	CostEst   string `json:"cost_est"`
	CostReal  string `json:"cost_real"`
	Gap       string `json:"gap"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

func (a Anomaly) ToDTO() AnomalyDTO {
	return AnomalyDTO{
		ID:        a.ID,
		RequestID: a.RequestID,
		HoldID:    a.HoldID,
		TenantID:  a.TenantID,
		CostEst:   moneyString(a.CostEst),
		CostReal:  moneyString(a.CostReal),
		Gap:       moneyString(a.Gap),
		Status:    a.Status,
		CreatedAt: a.CreatedAt.Format(time.RFC3339Nano),
	}
}

type TestTopup struct {
	ID        int64
	AccountID int64
	TenantID  int64
	Amount    decimal.Decimal
	Currency  string
	Memo      string
	CreatedAt time.Time
}

type TestTopupDTO struct {
	ID        int64  `json:"id"`
	AccountID int64  `json:"account_id"`
	TenantID  int64  `json:"tenant_id"`
	Amount    string `json:"amount"`
	Currency  string `json:"currency"`
	Memo      string `json:"memo"`
	CreatedAt string `json:"created_at"`
}

func (t TestTopup) ToDTO() TestTopupDTO {
	return TestTopupDTO{
		ID:        t.ID,
		AccountID: t.AccountID,
		TenantID:  t.TenantID,
		Amount:    moneyString(t.Amount),
		Currency:  t.Currency,
		Memo:      t.Memo,
		CreatedAt: t.CreatedAt.Format(time.RFC3339Nano),
	}
}

type ListFilter struct {
	TenantID  int64
	RequestID string
	Type      string
	Status    string
	Model     string
	From      time.Time
	To        time.Time
	Page      int
	PageSize  int
}

func (f ListFilter) LimitOffset() (int, int) {
	page := f.Page
	if page < 1 {
		page = 1
	}
	size := f.PageSize
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	return size, (page - 1) * size
}
