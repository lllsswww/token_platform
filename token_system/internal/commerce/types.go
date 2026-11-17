package commerce

import (
	"encoding/json"
	"time"

	"github.com/shopspring/decimal"
)

const (
	RechargeCreated   = "created"
	RechargeConfirmed = "confirmed"
	RechargeFailed    = "failed"

	OrderCreated   = "created"
	OrderPaid      = "paid"
	OrderCompleted = "completed"
	OrderClosed    = "closed"

	PayCreated  = "CREATED"
	PayPaying   = "PAYING"
	PayPaid     = "PAID"
	PayFailed   = "FAILED"
	PayRefunded = "REFUNDED"

	RefundNone        = ""
	RefundPending     = "pending"
	RefundSuccess     = "success"
	RefundFailed      = "failed"
	RefundUnsupported = "unsupported"

	PSPManual    = "manual"
	PSPWeChat    = "wechat"
	PSPAlipay    = "alipay"
	SKUBalance   = "BALANCE"
	OrderTypeNew = "new"

	BillUnbilled = "unbilled"
	BillBilled   = "billed"
	BillIssued   = "issued"
	BillOverdue  = "overdue"
	BillPaid     = "paid"

	TenantActive      = "active"
	TenantGracePeriod = "grace_period"
	TenantSuspended   = "suspended"
	ReasonManual      = "manual"
	ReasonArrears     = "arrears"

	ReconPending    = "pending"
	ReconMatched    = "matched"
	ReconMismatched = "mismatched"
	// ReconDrifted: bill amount frozen while live ledger grew (post-issue spend in same period).
	// Not a integrity failure; do not open recon tickets.
	ReconDrifted     = "drifted"
	InvoiceNone      = "none"
	InvoiceRequested = "requested"
	InvoiceIssued    = "issued"
	InvoiceCredited  = "credited"
	InvoiceRed       = "red"
	InvoicePartial   = "partial_red"

	// E-invoice document statuses (invoice.status).
	InvRequested = "requested"
	InvIssuing   = "issuing"
	InvIssued    = "issued"
	InvRejected  = "rejected"
	InvCredited  = "credited"

	ReconTicketOpen   = "open"
	ReconTicketClosed = "closed"

	TenantKindEnterprise = "enterprise"
	TenantKindPersonal   = "personal"
	CycleMinutely        = "minutely"
	CycleHourly          = "hourly"
	CycleDaily           = "daily"
	CycleWeekly          = "weekly"
	CycleMonthly         = "monthly"
	CycleQuarterly       = "quarterly"
	CycleYearly          = "yearly"

	IdemRecharge = "recharge"
	IdemPayment  = "payment"
	IdemOrder    = "order"
	IdemBillJob  = "bill_job"

	DefaultCurrency = "CNY"
)

type Recharge struct {
	RechargeNo  string
	TenantID    int64
	TenantName  string
	Amount      decimal.Decimal
	Currency    string
	Status      string
	PaymentNo   string
	ConfirmedAt time.Time
	HasConfirm  bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Payment     *Payment
}

type RechargeDTO struct {
	RechargeNo  string      `json:"recharge_no"`
	TenantID    int64       `json:"tenant_id"`
	TenantName  string      `json:"tenant_name,omitempty"`
	Amount      string      `json:"amount"`
	Currency    string      `json:"currency"`
	Status      string      `json:"status"`
	PaymentNo   string      `json:"payment_no,omitempty"`
	ConfirmedAt string      `json:"confirmed_at,omitempty"`
	CreatedAt   string      `json:"created_at"`
	UpdatedAt   string      `json:"updated_at"`
	Payment     *PaymentDTO `json:"payment,omitempty"`
}

func (r Recharge) ToDTO() RechargeDTO {
	dto := RechargeDTO{
		RechargeNo: r.RechargeNo,
		TenantID:   r.TenantID,
		TenantName: r.TenantName,
		Amount:     moneyString(r.Amount),
		Currency:   r.Currency,
		Status:     r.Status,
		PaymentNo:  r.PaymentNo,
		CreatedAt:  r.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:  r.UpdatedAt.Format(time.RFC3339Nano),
	}
	if r.HasConfirm {
		dto.ConfirmedAt = r.ConfirmedAt.Format(time.RFC3339Nano)
	}
	if r.Payment != nil {
		p := r.Payment.ToDTO()
		dto.Payment = &p
	}
	return dto
}

type Order struct {
	OrderNo      string
	TenantID     int64
	TenantName   string
	OrderType    string
	TotalAmount  decimal.Decimal
	Currency     string
	Status       string
	PaidAt       time.Time
	HasPaid      bool
	CompletedAt  time.Time
	HasComplete  bool
	ClosedAt     time.Time
	HasClosed    bool
	CloseReason  string
	BundleID     int64
	BundleName   string
	ScenarioName string
	Compose      bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	Items        []OrderItem
	Payments     []Payment
}

type OrderItem struct {
	ID                 int64
	OrderNo            string
	SKUID              int64
	SKUCode            string
	Quantity           decimal.Decimal
	UnitPrice          decimal.Decimal
	Amount             decimal.Decimal
	ResourceInstanceID string
}

type OrderDTO struct {
	OrderNo      string         `json:"order_no"`
	TenantID     int64          `json:"tenant_id"`
	TenantName   string         `json:"tenant_name,omitempty"`
	OrderType    string         `json:"order_type"`
	TotalAmount  string         `json:"total_amount"`
	Currency     string         `json:"currency"`
	Status       string         `json:"status"`
	PaidAt       string         `json:"paid_at,omitempty"`
	CompletedAt  string         `json:"completed_at,omitempty"`
	ClosedAt     string         `json:"closed_at,omitempty"`
	CloseReason  string         `json:"close_reason,omitempty"`
	BundleID     int64          `json:"bundle_id,omitempty"`
	BundleName   string         `json:"bundle_name,omitempty"`
	ScenarioName string         `json:"scenario_name,omitempty"`
	Compose      bool           `json:"compose"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
	Items        []OrderItemDTO `json:"items,omitempty"`
	Payments     []PaymentDTO   `json:"payments,omitempty"`
	Timeline     []TimelineStep `json:"timeline,omitempty"`
}

type OrderItemDTO struct {
	ID                 int64  `json:"id,omitempty"`
	SKUID              int64  `json:"sku_id,omitempty"`
	SKUCode            string `json:"sku_code"`
	Quantity           string `json:"quantity"`
	UnitPrice          string `json:"unit_price"`
	Amount             string `json:"amount"`
	ResourceInstanceID string `json:"resource_instance_id,omitempty"`
}

type TimelineStep struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	At    string `json:"at,omitempty"`
	Done  bool   `json:"done"`
}

func (o Order) ToDTO() OrderDTO {
	dto := OrderDTO{
		OrderNo:      o.OrderNo,
		TenantID:     o.TenantID,
		TenantName:   o.TenantName,
		OrderType:    o.OrderType,
		TotalAmount:  moneyString(o.TotalAmount),
		Currency:     o.Currency,
		Status:       o.Status,
		CloseReason:  o.CloseReason,
		BundleID:     o.BundleID,
		BundleName:   o.BundleName,
		ScenarioName: o.ScenarioName,
		Compose:      o.Compose,
		CreatedAt:    o.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:    o.UpdatedAt.Format(time.RFC3339Nano),
		Items:        make([]OrderItemDTO, 0, len(o.Items)),
		Payments:     make([]PaymentDTO, 0, len(o.Payments)),
	}
	if o.HasPaid {
		dto.PaidAt = o.PaidAt.Format(time.RFC3339Nano)
	}
	if o.HasComplete {
		dto.CompletedAt = o.CompletedAt.Format(time.RFC3339Nano)
	}
	if o.HasClosed {
		dto.ClosedAt = o.ClosedAt.Format(time.RFC3339Nano)
	}
	for _, it := range o.Items {
		dto.Items = append(dto.Items, OrderItemDTO{
			ID:                 it.ID,
			SKUID:              it.SKUID,
			SKUCode:            it.SKUCode,
			Quantity:           it.Quantity.String(),
			UnitPrice:          moneyString(it.UnitPrice),
			Amount:             moneyString(it.Amount),
			ResourceInstanceID: it.ResourceInstanceID,
		})
	}
	for _, p := range o.Payments {
		dto.Payments = append(dto.Payments, p.ToDTO())
	}
	dto.Timeline = orderTimeline(o)
	return dto
}

func orderTimeline(o Order) []TimelineStep {
	createdAt := o.CreatedAt.Format(time.RFC3339Nano)
	paidAt := ""
	if o.HasPaid {
		paidAt = o.PaidAt.Format(time.RFC3339Nano)
	}
	doneAt := ""
	if o.HasComplete {
		doneAt = o.CompletedAt.Format(time.RFC3339Nano)
	}
	closedAt := ""
	if o.HasClosed {
		closedAt = o.ClosedAt.Format(time.RFC3339Nano)
	}
	steps := []TimelineStep{
		{Key: OrderCreated, Label: "已创建", At: createdAt, Done: true},
		{Key: OrderPaid, Label: "已支付", At: paidAt, Done: o.HasPaid || o.Status == OrderPaid || o.Status == OrderCompleted},
		{Key: OrderCompleted, Label: "已完成", At: doneAt, Done: o.HasComplete || o.Status == OrderCompleted},
	}
	if o.Status == OrderClosed {
		steps = append(steps, TimelineStep{Key: OrderClosed, Label: "已关闭", At: closedAt, Done: true})
	}
	return steps
}

type Payment struct {
	PaymentNo           string
	RechargeNo          string
	OrderNo             string
	BillNo              string
	TenantID            int64
	PSP                 string
	Amount              decimal.Decimal
	Currency            string
	Status              string
	CallbackReceived    bool
	Settled             bool
	PaidAt              time.Time
	HasPaid             bool
	PSPTxnID            string
	CallbackPayloadHash string
	CallbackAt          time.Time
	HasCallbackAt       bool
	RefundNo            string
	RefundStatus        string
	PayURL              string
	QRCode              string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type PaymentDTO struct {
	PaymentNo           string `json:"payment_no"`
	RechargeNo          string `json:"recharge_no,omitempty"`
	OrderNo             string `json:"order_no,omitempty"`
	BillNo              string `json:"bill_no,omitempty"`
	TenantID            int64  `json:"tenant_id"`
	PSP                 string `json:"psp"`
	Amount              string `json:"amount"`
	Currency            string `json:"currency"`
	Status              string `json:"status"`
	CallbackReceived    bool   `json:"callback_received"`
	Settled             bool   `json:"settled"`
	PaidAt              string `json:"paid_at,omitempty"`
	PSPTxnID            string `json:"psp_txn_id,omitempty"`
	CallbackPayloadHash string `json:"callback_payload_hash,omitempty"`
	CallbackAt          string `json:"callback_at,omitempty"`
	RefundNo            string `json:"refund_no,omitempty"`
	RefundStatus        string `json:"refund_status,omitempty"`
	PayURL              string `json:"pay_url,omitempty"`
	QRCode              string `json:"qr_code,omitempty"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

func (p Payment) ToDTO() PaymentDTO {
	dto := PaymentDTO{
		PaymentNo:        p.PaymentNo,
		RechargeNo:       p.RechargeNo,
		OrderNo:          p.OrderNo,
		BillNo:           p.BillNo,
		TenantID:         p.TenantID,
		PSP:              p.PSP,
		Amount:           moneyString(p.Amount),
		Currency:         p.Currency,
		Status:           p.Status,
		CallbackReceived: p.CallbackReceived,
		Settled:          p.Settled,
		CreatedAt:        p.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:        p.UpdatedAt.Format(time.RFC3339Nano),
	}
	if p.HasPaid {
		dto.PaidAt = p.PaidAt.Format(time.RFC3339Nano)
	}
	if p.HasCallbackAt {
		dto.CallbackAt = p.CallbackAt.Format(time.RFC3339Nano)
	}
	dto.PSPTxnID = p.PSPTxnID
	dto.CallbackPayloadHash = p.CallbackPayloadHash
	dto.RefundNo = p.RefundNo
	dto.RefundStatus = p.RefundStatus
	dto.PayURL = p.PayURL
	dto.QRCode = p.QRCode
	return dto
}

type Bill struct {
	BillNo               string
	TenantID             int64
	TenantName           string
	BillingMode          string
	BillingCycle         string
	PeriodStart          time.Time
	PeriodEnd            time.Time
	Currency             string
	TokenCost            decimal.Decimal
	ComputeCost          decimal.Decimal
	StorageCost          decimal.Decimal
	NetworkCost          decimal.Decimal
	TotalAmount          decimal.Decimal
	Status               string
	PaidAt               time.Time
	HasPaid              bool
	ReconciliationStatus string
	InvoiceStatus        string
	DueAt                time.Time
	HasDue               bool
	OverdueAt            time.Time
	HasOverdue           bool
	CreatedAt            time.Time
	UpdatedAt            time.Time
	Lines                []BillLine
	Recon                ReconSnapshot
	Ratings              []json.RawMessage
	Adjustments          []BillAdjustment
	AdjustmentTotal      decimal.Decimal
}

type BillLine struct {
	Model        string
	RequestCount int64
	TotalTokens  int64
	TokenCost    decimal.Decimal
}

type ReconSnapshot struct {
	UsageTokens   int64  `json:"usage_tokens"`
	UsageRequests int64  `json:"usage_requests"`
	LedgerTokens  int64  `json:"ledger_tokens"`
	LedgerAmount  string `json:"ledger_amount"`
	BillAmount    string `json:"bill_amount"`
	AmountGap     string `json:"amount_gap"`
	TokenGap      int64  `json:"token_gap"`
	Status        string `json:"status"`
	Matched       bool   `json:"matched"`
	Reason        string `json:"reason,omitempty"` // matched | period_spend_drift | token_mismatch | amount_mismatch | funds_mismatch
	FundsSettled  string `json:"funds_settled,omitempty"`
	FundsExpected string `json:"funds_expected,omitempty"`
	FundsGap      string `json:"funds_gap,omitempty"`
	FundsStatus   string `json:"funds_status,omitempty"`
}

type BillAdjustment struct {
	AdjustmentNo  string
	BillNo        string
	TenantID      int64
	Amount        decimal.Decimal
	Reason        string
	InvoiceStatus string
	CreatedAt     time.Time
}

type BillAdjustmentDTO struct {
	AdjustmentNo  string `json:"adjustment_no"`
	BillNo        string `json:"bill_no"`
	TenantID      int64  `json:"tenant_id"`
	Amount        string `json:"amount"`
	Reason        string `json:"reason"`
	InvoiceStatus string `json:"invoice_status"`
	CreatedAt     string `json:"created_at"`
}

type BillDTO struct {
	BillNo               string              `json:"bill_no"`
	TenantID             int64               `json:"tenant_id"`
	TenantName           string              `json:"tenant_name,omitempty"`
	BillingMode          string              `json:"billing_mode,omitempty"`
	BillingCycle         string              `json:"billing_cycle"`
	PeriodStart          string              `json:"period_start"`
	PeriodEnd            string              `json:"period_end"`
	PeriodLabel          string              `json:"period_label"`
	Currency             string              `json:"currency"`
	TokenCost            string              `json:"token_cost"`
	ComputeCost          string              `json:"compute_cost"`
	StorageCost          string              `json:"storage_cost"`
	NetworkCost          string              `json:"network_cost"`
	TotalAmount          string              `json:"total_amount"`
	Status               string              `json:"status"`
	PaidAt               string              `json:"paid_at,omitempty"`
	ReconciliationStatus string              `json:"reconciliation_status"`
	InvoiceStatus        string              `json:"invoice_status"`
	DueAt                string              `json:"due_at,omitempty"`
	OverdueAt            string              `json:"overdue_at,omitempty"`
	CreatedAt            string              `json:"created_at"`
	UpdatedAt            string              `json:"updated_at"`
	Lines                []BillLineDTO       `json:"lines,omitempty"`
	Recon                *ReconSnapshot      `json:"recon,omitempty"`
	Ratings              []json.RawMessage   `json:"ratings,omitempty"`
	Adjustments          []BillAdjustmentDTO `json:"adjustments,omitempty"`
	AdjustmentTotal      string              `json:"adjustment_total,omitempty"`
}

type BillLineDTO struct {
	Model        string `json:"model"`
	RequestCount int64  `json:"request_count"`
	TotalTokens  int64  `json:"total_tokens"`
	TokenCost    string `json:"token_cost"`
}

func (b Bill) ToDTO() BillDTO {
	dto := BillDTO{
		BillNo:               b.BillNo,
		TenantID:             b.TenantID,
		TenantName:           b.TenantName,
		BillingMode:          b.BillingMode,
		BillingCycle:         b.BillingCycle,
		PeriodStart:          b.PeriodStart.Format(time.RFC3339Nano),
		PeriodEnd:            b.PeriodEnd.Format(time.RFC3339Nano),
		PeriodLabel:          PeriodLabel(b.PeriodStart, b.BillingCycle),
		Currency:             b.Currency,
		TokenCost:            moneyString(b.TokenCost),
		ComputeCost:          moneyString(b.ComputeCost),
		StorageCost:          moneyString(b.StorageCost),
		NetworkCost:          moneyString(b.NetworkCost),
		TotalAmount:          moneyString(b.TotalAmount),
		Status:               b.Status,
		ReconciliationStatus: b.ReconciliationStatus,
		InvoiceStatus:        b.InvoiceStatus,
		CreatedAt:            b.CreatedAt.Format(time.RFC3339Nano),
		UpdatedAt:            b.UpdatedAt.Format(time.RFC3339Nano),
		Lines:                make([]BillLineDTO, 0, len(b.Lines)),
	}
	if b.HasPaid {
		dto.PaidAt = b.PaidAt.Format(time.RFC3339Nano)
	}
	if b.HasDue {
		dto.DueAt = b.DueAt.Format(time.RFC3339Nano)
	}
	if b.HasOverdue {
		dto.OverdueAt = b.OverdueAt.Format(time.RFC3339Nano)
	}
	for _, ln := range b.Lines {
		dto.Lines = append(dto.Lines, BillLineDTO{
			Model:        ln.Model,
			RequestCount: ln.RequestCount,
			TotalTokens:  ln.TotalTokens,
			TokenCost:    moneyString(ln.TokenCost),
		})
	}
	if b.Recon.Status != "" {
		recon := b.Recon
		dto.Recon = &recon
	}
	if len(b.Ratings) > 0 {
		dto.Ratings = b.Ratings
	}
	if b.AdjustmentTotal.GreaterThan(decimal.Zero) {
		dto.AdjustmentTotal = moneyString(b.AdjustmentTotal)
	}
	if len(b.Adjustments) > 0 {
		dto.Adjustments = make([]BillAdjustmentDTO, 0, len(b.Adjustments))
		for _, adj := range b.Adjustments {
			dto.Adjustments = append(dto.Adjustments, BillAdjustmentDTO{
				AdjustmentNo:  adj.AdjustmentNo,
				BillNo:        adj.BillNo,
				TenantID:      adj.TenantID,
				Amount:        moneyString(adj.Amount),
				Reason:        adj.Reason,
				InvoiceStatus: adj.InvoiceStatus,
				CreatedAt:     adj.CreatedAt.Format(time.RFC3339Nano),
			})
		}
	}
	return dto
}

// ListFilter is the paging and filter of the commerce lists. From and To are a
// creation-time window with BOTH ends inclusive; ListOrders and ListRecharges
// apply it (the other lists take the fields but ignore them). created_at is
// DATETIME(3), so a caller that wants "up to, not including, T" sends T minus
// one millisecond.
type ListFilter struct {
	TenantID int64
	Status   string
	PSP      string
	From     time.Time
	To       time.Time
	Page     int
	PageSize int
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
