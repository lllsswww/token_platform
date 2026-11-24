package commerce

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/notify"
	"token_system/internal/observe"
	"token_system/internal/store"
)

type Service struct {
	Store         *Store
	Billing       *billing.Service
	Catalog       *catalog.Service
	Provider      PaymentProvider
	Providers     *ProviderRegistry
	DefaultPSP    string
	UnverifiedMax decimal.Decimal
	PayTimeout    time.Duration
	Sandbox       bool
	Bus           Bus
	Now           func() time.Time
	Loc           *time.Location
	Threshold     decimal.Decimal
	Alerts        *observe.Alerts
	Notices       *notify.Service
	GraceDays     int
	DueDays       int
	Tokens        interface {
		DropMany(ctx context.Context, hashes []string)
	}
}

func NewService(store *Store, bill *billing.Service) *Service {
	return &Service{
		Store:     store,
		Billing:   bill,
		Provider:  ManualProvider{},
		Bus:       LogBus{},
		Now:       time.Now,
		Loc:       time.Local,
		Threshold: decimal.New(1, -8),
	}
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) loc() *time.Location {
	if s != nil && s.Loc != nil {
		return s.Loc
	}
	return time.Local
}

func (s *Service) provider() PaymentProvider {
	return s.providerFor("")
}

func (s *Service) defaultPSP() string {
	if s != nil && strings.TrimSpace(s.DefaultPSP) != "" {
		return NormalizePSP(s.DefaultPSP)
	}
	if s != nil && s.Providers != nil && s.Providers.Default != "" {
		return s.Providers.Default
	}
	return PSPWeChat
}

func (s *Service) providerFor(psp string) PaymentProvider {
	name := NormalizePSP(psp)
	if name == "" {
		name = s.defaultPSP()
	}
	if s != nil && s.Providers != nil {
		return s.Providers.For(name)
	}
	if s != nil && s.Provider != nil {
		return s.Provider
	}
	if name == PSPManual {
		return ManualProvider{}
	}
	return ManualProvider{}
}

func (s *Service) choosePSP(raw string) string {
	name := NormalizePSP(raw)
	if name == "" {
		return s.defaultPSP()
	}
	return name
}

func (s *Service) payTimeout() time.Duration {
	if s != nil && s.PayTimeout > 0 {
		return s.PayTimeout
	}
	return 2 * time.Minute
}

func (s *Service) checkUnverifiedLimit(amount decimal.Decimal) error {
	if s == nil || s.UnverifiedMax.LessThanOrEqual(decimal.Zero) {
		return nil
	}
	if amount.GreaterThan(s.UnverifiedMax) {
		return ErrAmountExceedsUnverified
	}
	return nil
}

func (s *Service) decoratePayment(p Payment) Payment {
	if p.PaymentNo == "" || p.Status == PayPaid || p.Status == PayRefunded || p.Status == PayFailed {
		return p
	}
	if hmac, ok := s.providerFor(p.PSP).(*HMACProvider); ok {
		p.PayURL = hmac.payURL(p.PaymentNo)
		p.QRCode = p.PayURL
	}
	return p
}

func (s *Service) bus() Bus {
	if s != nil && s.Bus != nil {
		return s.Bus
	}
	return LogBus{}
}

func (s *Service) gapLimit() decimal.Decimal {
	if s != nil && s.Threshold.GreaterThan(decimal.Zero) {
		return s.Threshold
	}
	return decimal.New(1, -8)
}

type CreateRechargeIn struct {
	TenantID int64  `json:"tenant_id"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	PSP      string `json:"psp"`
	IdemKey  string `json:"idem_key"`
}

func (s *Service) CreateRecharge(ctx context.Context, in CreateRechargeIn) (Recharge, error) {
	if in.TenantID <= 0 {
		return Recharge{}, ErrTenantRequired
	}
	amount, err := parseMoney(in.Amount)
	if err != nil {
		return Recharge{}, err
	}
	cur, err := s.Store.TenantCurrency(ctx, in.TenantID)
	if err != nil {
		return Recharge{}, wrapNotFound(err)
	}
	if c := normalizeCurrency(in.Currency); c != "" && in.Currency != "" {
		cur = c
	}
	if err := s.checkUnverifiedLimit(amount); err != nil {
		return Recharge{}, err
	}
	psp := s.choosePSP(in.PSP)
	hash := hashBody(fmt.Sprintf("%d|%s|%s|%s", in.TenantID, amount.StringFixed(8), cur, psp))
	if in.IdemKey != "" {
		if rec, err := s.reuseIdem(ctx, in.IdemKey, IdemRecharge, hash); err != nil {
			return Recharge{}, err
		} else if rec != "" {
			return s.Store.GetRecharge(ctx, rec)
		}
	}

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Recharge{}, err
	}
	defer func() { _ = tx.Rollback() }()

	r := Recharge{
		RechargeNo: "RCH" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		TenantID:   in.TenantID,
		Amount:     amount,
		Currency:   cur,
		Status:     RechargeCreated,
	}
	p := Payment{
		PaymentNo:  "PAY" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		RechargeNo: r.RechargeNo,
		TenantID:   in.TenantID,
		PSP:        psp,
		Amount:     amount,
		Currency:   cur,
		Status:     PayCreated,
	}
	intent, err := s.providerFor(psp).Charge(ctx, p)
	if err != nil {
		return Recharge{}, err
	}
	if intent.PSP != "" {
		p.PSP = intent.PSP
	}
	if intent.Status != "" {
		p.Status = intent.Status
	}
	p.PSPTxnID = intent.PSPTxnID
	p.PayURL = intent.PayURL
	p.QRCode = intent.QRCode
	r.PaymentNo = p.PaymentNo
	if err := s.Store.InsertRecharge(ctx, tx, r); err != nil {
		return Recharge{}, err
	}
	if err := s.Store.InsertPayment(ctx, tx, p); err != nil {
		return Recharge{}, err
	}
	if in.IdemKey != "" {
		if err := s.Store.InsertIdem(ctx, tx, in.IdemKey, IdemRecharge, RechargeCreated, hash, r.RechargeNo); err != nil {
			if isDup(err) {
				_ = tx.Rollback()
				if rec, err := s.reuseIdem(ctx, in.IdemKey, IdemRecharge, hash); err != nil {
					return Recharge{}, err
				} else if rec != "" {
					return s.Store.GetRecharge(ctx, rec)
				}
			}
			return Recharge{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Recharge{}, err
	}
	out, err := s.Store.GetRecharge(ctx, r.RechargeNo)
	if err != nil {
		return Recharge{}, err
	}
	if out.Payment != nil {
		pay := s.decoratePayment(*out.Payment)
		out.Payment = &pay
	} else {
		pay := s.decoratePayment(p)
		out.Payment = &pay
	}
	return out, nil
}

func (s *Service) ConfirmRecharge(ctx context.Context, rechargeNo string) (Recharge, error) {
	rechargeNo = strings.TrimSpace(rechargeNo)
	if rechargeNo == "" {
		return Recharge{}, ErrNotFound
	}
	r, err := s.Store.GetRecharge(ctx, rechargeNo)
	if err != nil {
		return Recharge{}, wrapNotFound(err)
	}
	if r.Status == RechargeConfirmed {
		return r, nil
	}
	if r.Status != RechargeCreated {
		return Recharge{}, ErrRechargeStatusInvalid
	}
	payNo := strings.TrimSpace(r.PaymentNo)
	if payNo == "" {
		tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return Recharge{}, err
		}
		pay, findErr := s.Store.FindOpenPayment(ctx, tx, r.RechargeNo, "")
		_ = tx.Rollback()
		if findErr != nil {
			return Recharge{}, wrapNotFound(findErr)
		}
		payNo = pay.PaymentNo
	}
	if err := s.finishPayment(ctx, payNo); err != nil {
		return Recharge{}, err
	}
	return s.Store.GetRecharge(ctx, rechargeNo)
}

type CreateOrderIn struct {
	TenantID int64         `json:"tenant_id"`
	Amount   string        `json:"amount"`
	Currency string        `json:"currency"`
	SKUCode  string        `json:"sku_code"`
	BundleID int64         `json:"bundle_id"`
	Items    []OrderLineIn `json:"items"`
	Compose  bool          `json:"compose"`
	IdemKey  string        `json:"idem_key"`
	// BindTo is the instance an additional purchase stays with. Empty for an
	// ordinary order. ClusterRef, when set, must be that instance's cluster;
	// the platform does not move the order, and the customer UI does not send it.
	BindTo     string `json:"bind_to,omitempty"`
	ClusterRef string `json:"cluster_ref,omitempty"`
}

type OrderLineIn struct {
	SKUCode  string `json:"sku_code"`
	Quantity string `json:"quantity"`
}

func (s *Service) CreateOrder(ctx context.Context, in CreateOrderIn) (Order, error) {
	if in.TenantID <= 0 {
		return Order{}, ErrTenantRequired
	}
	cur, err := s.Store.TenantCurrency(ctx, in.TenantID)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if c := strings.TrimSpace(in.Currency); c != "" {
		cur = normalizeCurrency(c)
	}
	if in.BundleID > 0 && orderHasExplicitSKU(in) {
		return Order{}, fmt.Errorf("%w: 套餐和商品明细不能同时提交", catalog.ErrInvalid)
	}
	if in.Compose && (in.BundleID > 0 || strings.TrimSpace(in.SKUCode) != "") {
		return Order{}, fmt.Errorf("%w: 自由搭配只提交 items", catalog.ErrInvalid)
	}
	items, total, anchor, err := s.buildOrderItems(ctx, in)
	if err != nil {
		return Order{}, err
	}
	// The extra fields are omitted when this is not an additional purchase, so
	// an idempotency key recorded before bind_to existed still matches.
	ident := fmt.Sprintf("%d|%s|%s|%d|%t|%s", in.TenantID, total.StringFixed(8), cur, in.BundleID, in.Compose, itemHash(items))
	if strings.TrimSpace(in.BindTo) != "" || strings.TrimSpace(in.ClusterRef) != "" {
		ident += "|" + strings.TrimSpace(in.BindTo) + "|" + strings.TrimSpace(in.ClusterRef)
	}
	hash := hashBody(ident)
	if in.IdemKey != "" {
		if rec, err := s.reuseIdem(ctx, in.IdemKey, IdemOrder, hash); err != nil {
			return Order{}, err
		} else if rec != "" {
			return s.Store.GetOrder(ctx, rec)
		}
	}

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Order{}, err
	}
	defer func() { _ = tx.Rollback() }()

	o := Order{
		OrderNo:     "ORD" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		TenantID:    in.TenantID,
		OrderType:   OrderTypeNew,
		TotalAmount: total,
		Currency:    cur,
		Status:      OrderCreated,
		BundleID:    in.BundleID,
		Compose:     in.Compose,
		Items:       items,
	}
	if err := s.Store.InsertOrder(ctx, tx, o); err != nil {
		return Order{}, err
	}
	if strings.TrimSpace(in.BindTo) != "" {
		anchor.OrderNo = o.OrderNo
		if err := savePurchaseAnchorTx(ctx, tx, anchor); err != nil {
			return Order{}, err
		}
	}
	if in.IdemKey != "" {
		if err := s.Store.InsertIdem(ctx, tx, in.IdemKey, IdemOrder, OrderCreated, hash, o.OrderNo); err != nil {
			if isDup(err) {
				_ = tx.Rollback()
				if rec, err := s.reuseIdem(ctx, in.IdemKey, IdemOrder, hash); err != nil {
					return Order{}, err
				} else if rec != "" {
					return s.Store.GetOrder(ctx, rec)
				}
			}
			return Order{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return s.Store.GetOrder(ctx, o.OrderNo)
}

func (s *Service) buildOrderItems(ctx context.Context, in CreateOrderIn) ([]OrderItem, decimal.Decimal, catalog.PurchaseAnchor, error) {
	codes := make([]string, 0)
	for _, it := range in.Items {
		if c := strings.TrimSpace(it.SKUCode); c != "" && !strings.EqualFold(c, SKUBalance) {
			codes = append(codes, c)
		}
	}
	sku := strings.TrimSpace(in.SKUCode)
	if sku != "" && !strings.EqualFold(sku, SKUBalance) {
		codes = append(codes, sku)
	}
	if in.BundleID > 0 || len(codes) > 0 {
		if s.Catalog == nil {
			return nil, decimal.Zero, catalog.PurchaseAnchor{}, fmt.Errorf("catalog is not configured")
		}
		qtyByCode := map[string]decimal.Decimal{}
		for _, it := range in.Items {
			if q := strings.TrimSpace(it.Quantity); q != "" {
				d, err := decimal.NewFromString(q)
				if err == nil && d.GreaterThan(decimal.Zero) {
					qtyByCode[strings.TrimSpace(it.SKUCode)] = d
				}
			}
		}
		var bind *catalog.BindToRequest
		if id := strings.TrimSpace(in.BindTo); id != "" {
			bind = &catalog.BindToRequest{
				OrderNo:          "preview",
				AnchorInstanceID: id,
				BuyerTenantID:    in.TenantID,
				RequestedCluster: in.ClusterRef,
				Now:              s.now(),
			}
		}
		plan, anchor, err := s.Catalog.PreviewPlanBound(ctx, codes, qtyByCode, in.BundleID, in.Compose, bind)
		if err != nil {
			return nil, decimal.Zero, catalog.PurchaseAnchor{}, err
		}
		items := make([]OrderItem, 0, len(plan))
		total := decimal.Zero
		for _, p := range plan {
			qty := p.Quantity
			if q, ok := qtyByCode[p.SKUCode]; ok {
				qty = q
			}
			if qty.LessThanOrEqual(decimal.Zero) {
				qty = decimal.NewFromInt(1)
			}
			amt := p.UnitPrice.Mul(qty)
			items = append(items, OrderItem{
				SKUID:     p.SKUID,
				SKUCode:   p.SKUCode,
				Quantity:  qty,
				UnitPrice: p.UnitPrice,
				Amount:    amt,
			})
			total = total.Add(amt)
		}
		return items, total, anchor, nil
	}
	return nil, decimal.Zero, catalog.PurchaseAnchor{}, fmt.Errorf("%w: 预付入账请使用充值单，订单只出售商品", ErrInvalidAmount)
}

func savePurchaseAnchorTx(ctx context.Context, tx *sql.Tx, anchor catalog.PurchaseAnchor) error {
	row := store.PurchaseAnchor{
		OrderNo:          anchor.OrderNo,
		AnchorInstanceID: anchor.AnchorInstanceID,
		TenantID:         anchor.TenantID,
		ClusterRef:       anchor.ClusterRef,
		Status:           anchor.Status,
	}
	if anchor.HasRetainUntil {
		row.StorageRetainUntil = sql.NullTime{Time: anchor.StorageRetainUntil, Valid: true}
	}
	return (&store.Store{}).SavePurchaseAnchorTx(ctx, tx, row)
}

func orderHasExplicitSKU(in CreateOrderIn) bool {
	if sku := strings.TrimSpace(in.SKUCode); sku != "" && !strings.EqualFold(sku, SKUBalance) {
		return true
	}
	for _, it := range in.Items {
		if c := strings.TrimSpace(it.SKUCode); c != "" && !strings.EqualFold(c, SKUBalance) {
			return true
		}
	}
	return false
}

func itemHash(items []OrderItem) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s:%s:%s", it.SKUCode, it.Quantity.String(), it.Amount.StringFixed(8)))
	}
	return strings.Join(parts, ",")
}

func (s *Service) PayOrder(ctx context.Context, orderNo, idemKey, psp string) (Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return Order{}, ErrNotFound
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Order{}, err
	}
	defer func() { _ = tx.Rollback() }()

	o, err := s.Store.GetOrderTx(ctx, tx, orderNo)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if o.Status != OrderCreated {
		return Order{}, ErrOrderStatusInvalid
	}
	if err := s.checkUnverifiedLimit(o.TotalAmount); err != nil {
		return Order{}, err
	}
	chosen := s.choosePSP(psp)
	p, findErr := s.Store.LookupOpenOrderPayment(ctx, tx, o.OrderNo)
	reused := findErr == nil
	if findErr != nil && !errors.Is(findErr, sql.ErrNoRows) {
		return Order{}, findErr
	}
	if !reused {
		p = Payment{
			PaymentNo: "PAY" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
			OrderNo:   o.OrderNo,
			TenantID:  o.TenantID,
			PSP:       chosen,
			Amount:    o.TotalAmount,
			Currency:  o.Currency,
			Status:    PayCreated,
		}
		intent, err := s.providerFor(chosen).Charge(ctx, p)
		if err != nil {
			return Order{}, err
		}
		if intent.PSP != "" {
			p.PSP = intent.PSP
		}
		if intent.Status != "" {
			p.Status = intent.Status
		}
		p.PSPTxnID = intent.PSPTxnID
		p.PayURL = intent.PayURL
		p.QRCode = intent.QRCode
		if err := s.Store.InsertPayment(ctx, tx, p); err != nil {
			return Order{}, err
		}
	}
	if idemKey != "" {
		hash := hashBody(orderNo + "|" + p.PaymentNo)
		_ = s.Store.InsertIdem(ctx, tx, idemKey, IdemPayment, p.Status, hash, p.PaymentNo)
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	if reused && p.PSP != chosen && chosen != "" {
		if _, err := s.Store.DB.ExecContext(ctx, `
			UPDATE payment_record SET psp = ? WHERE payment_no = ? AND settled = 0`, chosen, p.PaymentNo); err != nil {
			return Order{}, err
		}
		p.PSP = chosen
	}
	if s.Sandbox {
		if err := s.finishPayment(ctx, p.PaymentNo); err != nil {
			return Order{}, err
		}
	}
	return s.readyOrder(ctx, orderNo)
}

func (s *Service) readyOrder(ctx context.Context, orderNo string) (Order, error) {
	out, err := s.Store.GetOrder(ctx, orderNo)
	if err != nil {
		return Order{}, err
	}
	for i := range out.Payments {
		out.Payments[i] = s.decoratePayment(out.Payments[i])
	}
	return out, nil
}

func (s *Service) ConfirmOrder(ctx context.Context, orderNo string) (Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return Order{}, ErrNotFound
	}
	o, err := s.Store.GetOrder(ctx, orderNo)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if o.Status == OrderPaid || o.Status == OrderCompleted {
		return o, nil
	}
	if o.Status != OrderCreated {
		return Order{}, ErrOrderStatusInvalid
	}
	payNo := ""
	if len(o.Payments) > 0 {
		payNo = o.Payments[len(o.Payments)-1].PaymentNo
	}
	if payNo == "" {
		tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			return Order{}, err
		}
		pay, findErr := s.Store.FindOpenPayment(ctx, tx, "", o.OrderNo)
		if findErr == nil {
			payNo = pay.PaymentNo
			_ = tx.Rollback()
		} else {
			pay = Payment{
				PaymentNo: "PAY" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
				OrderNo:   o.OrderNo,
				TenantID:  o.TenantID,
				PSP:       PSPManual,
				Amount:    o.TotalAmount,
				Currency:  o.Currency,
				Status:    PayCreated,
			}
			if err := s.Store.InsertPayment(ctx, tx, pay); err != nil {
				_ = tx.Rollback()
				return Order{}, err
			}
			if err := tx.Commit(); err != nil {
				return Order{}, err
			}
			payNo = pay.PaymentNo
		}
	}
	if err := s.finishPayment(ctx, payNo); err != nil {
		return Order{}, err
	}
	return s.readyOrder(ctx, orderNo)
}

func (s *Service) CompleteOrder(ctx context.Context, orderNo string) (Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	o, err := s.Store.GetOrder(ctx, orderNo)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if o.Status == OrderCompleted {
		return o, nil
	}
	if o.Status == OrderCreated {
		return Order{}, ErrOrderPaymentRequired
	}
	if isResourceOrder(o) {
		return Order{}, fmt.Errorf("%w: 资源单在开通成功后自动完成", ErrOrderStatusInvalid)
	}
	if o.Status != OrderPaid {
		return Order{}, ErrOrderStatusInvalid
	}
	now := s.now()
	if _, err := s.Store.DB.ExecContext(ctx, `
		UPDATE `+"`order`"+` SET status = ?, completed_at = ? WHERE order_no = ? AND status = ?`,
		OrderCompleted, now, orderNo, OrderPaid); err != nil {
		return Order{}, err
	}
	return s.Store.GetOrder(ctx, orderNo)
}

func (s *Service) CloseOrder(ctx context.Context, orderNo, reason string) (Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	if orderNo == "" {
		return Order{}, ErrNotFound
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Order{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Void unsettled payments before taking the order lock's companion rows.
	// The payment update runs first so a callback, which locks the payment then the order, cannot credit a closed order.
	if _, err := tx.ExecContext(ctx, `
		UPDATE payment_record SET status = ?
		WHERE order_no = ? AND settled = 0 AND status IN (?, ?)`,
		PayFailed, orderNo, PayCreated, PayPaying); err != nil {
		return Order{}, err
	}
	o, err := s.Store.GetOrderTx(ctx, tx, orderNo)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if o.Status != OrderCreated {
		return Order{}, ErrOrderStatusInvalid
	}
	now := s.now()
	if reason == "" {
		reason = "closed"
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE `+"`order`"+` SET status = ?, closed_at = ?, close_reason = ? WHERE order_no = ? AND status = ?`,
		OrderClosed, now, reason, orderNo, OrderCreated)
	if err != nil {
		return Order{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Order{}, ErrOrderStatusInvalid
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return s.readyOrder(ctx, orderNo)
}

func (s *Service) RefundOrder(ctx context.Context, orderNo string) (Order, error) {
	orderNo = strings.TrimSpace(orderNo)
	o, err := s.Store.GetOrder(ctx, orderNo)
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if o.Status != OrderPaid && o.Status != OrderCompleted {
		return Order{}, ErrOrderStatusInvalid
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Order{}, err
	}
	pay, err := s.Store.GetLatestPaymentTx(ctx, tx, "", orderNo)
	_ = tx.Rollback()
	if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if _, err := s.RefundPayment(ctx, pay.PaymentNo); err != nil {
		return Order{}, err
	}
	return s.readyOrder(ctx, orderNo)
}

func (s *Service) settlePaymentTx(ctx context.Context, tx *sql.Tx, pay Payment, tenantID int64, amount decimal.Decimal, extra settleExtra) error {
	if pay.Status == PayPaid && pay.Settled {
		return nil
	}
	if pay.Status != PayCreated && pay.Status != PayPaying && pay.Status != PayPaid {
		return ErrOrderStatusInvalid
	}
	now := s.now()
	res, err := tx.ExecContext(ctx, `
		UPDATE payment_record
		SET status = ?, settled = 1, paid_at = ?, psp_txn_id = COALESCE(NULLIF(?, ''), psp_txn_id)
		WHERE payment_no = ? AND settled = 0`,
		PayPaid, now, extra.PSPTxnID, pay.PaymentNo)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil
	}
	if amount.LessThanOrEqual(decimal.Zero) {
		return nil
	}
	return s.Billing.TopUpTx(ctx, tx, billing.TopUpReq{
		TenantID: tenantID,
		Amount:   amount,
		RefNo:    pay.PaymentNo,
	})
}

type settleExtra struct {
	PSPTxnID string
}

func isResourceOrder(o Order) bool {
	for _, it := range o.Items {
		code := strings.TrimSpace(it.SKUCode)
		if code != "" && !strings.EqualFold(code, SKUBalance) {
			return true
		}
	}
	return false
}

func balanceAmount(o Order) decimal.Decimal {
	sum := decimal.Zero
	resource := false
	for _, it := range o.Items {
		code := strings.TrimSpace(it.SKUCode)
		if strings.EqualFold(code, SKUBalance) || code == "" {
			sum = sum.Add(it.Amount)
			continue
		}
		resource = true
		if it.Amount.GreaterThan(decimal.Zero) {
			sum = sum.Add(it.Amount)
		}
	}
	if !resource {
		return o.TotalAmount
	}
	return sum
}

func (s *Service) CompletePaidOrder(ctx context.Context, orderNo string) error {
	_, err := s.CompleteOrder(ctx, orderNo)
	return err
}

func (s *Service) reuseIdem(ctx context.Context, key, typ, hash string) (string, error) {
	st, oldHash, resource, ok, err := s.Store.GetIdem(ctx, key, typ)
	if err != nil || !ok {
		return "", err
	}
	_ = st
	if oldHash != "" && oldHash != hash {
		return "", ErrIdempotencyConflict
	}
	return resource, nil
}

type GenerateBillIn struct {
	TenantID int64  `json:"tenant_id"`
	Period   string `json:"period"`
	Preview  bool   `json:"preview"`
}

func (s *Service) GenerateBill(ctx context.Context, in GenerateBillIn) (Bill, error) {
	if in.TenantID <= 0 {
		return Bill{}, ErrTenantRequired
	}
	cycle, err := s.Store.TenantCycle(ctx, in.TenantID)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	start, end, err := ParseCyclePeriod(in.Period, cycle, s.loc())
	if err != nil {
		return Bill{}, err
	}
	// Mainstream prepaid practice: formal statements issue only after the period closes.
	// Preview stays allowed for mid-period estimates. Auto job already uses ClosedPeriodsToIssue.
	if !in.Preview && s.now().Before(end) {
		return Bill{}, ErrPeriodNotClosed
	}
	idemKey := fmt.Sprintf("bill:%d:%s", in.TenantID, PeriodKey(start, cycle))
	hash := hashBody(idemKey)
	if rec, err := s.reuseIdem(ctx, idemKey, IdemBillJob, hash); err != nil {
		return Bill{}, err
	} else if rec != "" {
		existing, getErr := s.Store.GetBill(ctx, rec)
		if getErr == nil {
			if billAmountLocked(existing.Status) {
				return s.withRecon(ctx, existing), nil
			}
		}
	}

	tokenCost, computeCost, storageCost, networkCost, _, err := s.Billing.Store.SumChargesByKind(ctx, in.TenantID, start, end)
	if err != nil {
		return Bill{}, err
	}
	byModel, err := s.Billing.Store.SumChargesByModel(ctx, in.TenantID, start, end)
	if err != nil {
		return Bill{}, err
	}
	cur, err := s.Store.TenantCurrency(ctx, in.TenantID)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	status := BillBilled
	if in.Preview {
		status = BillUnbilled
	}
	total := tokenCost.Add(computeCost).Add(storageCost).Add(networkCost)
	mode, err := s.Store.TenantBillingMode(ctx, in.TenantID)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	b := Bill{
		BillNo:               billNo(in.TenantID, start, cycle),
		TenantID:             in.TenantID,
		BillingCycle:         cycle,
		PeriodStart:          start,
		PeriodEnd:            end,
		Currency:             cur,
		TokenCost:            tokenCost,
		ComputeCost:          computeCost,
		StorageCost:          storageCost,
		NetworkCost:          networkCost,
		TotalAmount:          total,
		Status:               status,
		ReconciliationStatus: ReconPending,
		InvoiceStatus:        invoiceForStatus(status),
		BillingMode:          mode,
		Lines:                make([]BillLine, 0, len(byModel)),
	}
	if status == BillBilled && billNeedsCollection(mode, total) {
		due := s.now().Add(time.Duration(s.dueDays()) * 24 * time.Hour)
		b.DueAt = due
		b.HasDue = true
	}
	for _, row := range byModel {
		b.Lines = append(b.Lines, BillLine{
			Model:        row.Model,
			RequestCount: row.RequestCount,
			TotalTokens:  row.Tokens,
			TokenCost:    row.Amount,
		})
	}

	if existing, err := s.Store.GetBillByPeriod(ctx, in.TenantID, start); err == nil {
		if billAmountLocked(existing.Status) {
			return s.withRecon(ctx, existing), nil
		}
		if in.Preview || existing.Status == BillUnbilled {
			return s.withRecon(ctx, existing), nil
		}
	}

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Bill{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.Store.InsertBill(ctx, tx, b); err != nil {
		if isDup(err) {
			_ = tx.Rollback()
			existing, getErr := s.Store.GetBillByPeriod(ctx, in.TenantID, start)
			if getErr != nil {
				return Bill{}, getErr
			}
			return s.withRecon(ctx, existing), nil
		}
		return Bill{}, err
	}
	_ = s.Store.InsertIdem(ctx, tx, idemKey, IdemBillJob, status, hash, b.BillNo)
	if err := tx.Commit(); err != nil {
		return Bill{}, err
	}
	if !in.Preview {
		s.emitBillIssued(ctx, b.TenantID, b.BillNo)
	}
	out, err := s.Store.GetBill(ctx, b.BillNo)
	if err != nil {
		return Bill{}, err
	}
	return s.withRecon(ctx, out), nil
}

func (s *Service) emitRecharge(ctx context.Context, tenantID int64, rechargeNo, amount string) {
	if s == nil || s.Notices == nil {
		return
	}
	ev, ok := notify.RechargeEvent(tenantID, rechargeNo, amount)
	if !ok {
		return
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		fmt.Printf("notify recharge %s: %v\n", rechargeNo, err)
	}
}

func (s *Service) emitBillIssued(ctx context.Context, tenantID int64, billNo string) {
	if s == nil || s.Notices == nil {
		return
	}
	ev, ok := notify.BillIssuedEvent(tenantID, billNo)
	if !ok {
		return
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		fmt.Printf("notify bill %s: %v\n", billNo, err)
	}
}

func billAmountLocked(status string) bool {
	switch status {
	case BillBilled, BillIssued, BillOverdue, BillPaid:
		return true
	default:
		return false
	}
}

func (s *Service) withRecon(ctx context.Context, b Bill) Bill {
	if b.BillNo == "" {
		return b
	}
	b.Adjustments, b.AdjustmentTotal = s.Store.ListAdjustments(ctx, b.BillNo)
	b.Recon = s.ReconcileBill(ctx, b.BillNo)
	b.ReconciliationStatus = b.Recon.Status
	s.attachRatings(ctx, &b)
	return b
}

func (s *Service) GenerateClosedMonths(ctx context.Context, asOf time.Time) (int, error) {
	tenants, err := s.Store.ListTenantCycles(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range tenants {
		for _, p := range ClosedPeriodsToIssue(asOf, t.Cycle, s.loc()) {
			tokenCost, computeCost, storageCost, networkCost, _, err := s.Billing.Store.SumChargesByKind(ctx, t.ID, p.Start, p.End)
			if err != nil {
				return n, err
			}
			if tokenCost.Add(computeCost).Add(storageCost).Add(networkCost).LessThanOrEqual(decimal.Zero) {
				if _, err := s.Store.GetBillByPeriod(ctx, t.ID, p.Start); err == nil {
					continue
				}
				continue
			}
			if _, err := s.GenerateBill(ctx, GenerateBillIn{TenantID: t.ID, Period: FormatPeriod(p.Start, t.Cycle)}); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

func (s *Service) ReconcileBill(ctx context.Context, billNo string) ReconSnapshot {
	b, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return ReconSnapshot{Status: ReconPending}
	}
	snap := s.computeRecon(ctx, b)
	_ = s.Store.UpdateBillRecon(ctx, billNo, snap.Status)
	switch snap.Status {
	case ReconMismatched:
		fmt.Printf("commerce recon mismatched bill=%s tenant=%d amount_gap=%s token_gap=%d reason=%s\n",
			b.BillNo, b.TenantID, snap.AmountGap, snap.TokenGap, snap.Reason)
		s.upsertOpenReconTicket(ctx, b, snap)
		if s.Alerts != nil {
			s.Alerts.Put(ctx, observe.Alert{
				ID:       "recon:" + b.BillNo,
				Severity: "red",
				Title:    "对账失败",
				Detail:   "bill " + b.BillNo + " mismatched (" + snap.Reason + ")",
				Source:   "billing",
			})
		}
	case ReconDrifted:
		fmt.Printf("commerce recon drifted bill=%s tenant=%d amount_gap=%s (post-issue spend)\n",
			b.BillNo, b.TenantID, snap.AmountGap)
		// No recon ticket / red alert: expected when statement froze mid-period or spend continued.
	}
	return snap
}

func (s *Service) computeRecon(ctx context.Context, b Bill) ReconSnapshot {
	ledgerAmt, _, errAmt := s.Billing.Store.SumCharges(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	ledgerTok, errTok := s.Billing.Store.SumReconLedgerTokens(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	usageTok, usageReq, errUsage := s.Billing.Store.SumChargeableUsage(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	if errAmt != nil || errTok != nil || errUsage != nil {
		return ReconSnapshot{Status: ReconPending, Reason: "recon_query_failed"}
	}
	amtGap := ledgerAmt.Sub(b.TotalAmount).Abs()
	tokGap := ledgerTok - usageTok
	if tokGap < 0 {
		tokGap = -tokGap
	}
	fundsSettled, fundsExpected, fundsGap, fundsStatus := s.fundsRecon(ctx, b)
	status, reason := classifyRecon(classifyReconIn{
		BillAmount:   b.TotalAmount,
		LedgerAmount: ledgerAmt,
		AmountGap:    amtGap,
		TokenGap:     tokGap,
		FundsStatus:  fundsStatus,
		GapLimit:     s.gapLimit(),
	})
	return ReconSnapshot{
		UsageTokens:   usageTok,
		UsageRequests: usageReq,
		LedgerTokens:  ledgerTok,
		LedgerAmount:  moneyString(ledgerAmt),
		BillAmount:    moneyString(b.TotalAmount),
		AmountGap:     moneyString(amtGap),
		TokenGap:      tokGap,
		Status:        status,
		Matched:       status == ReconMatched,
		Reason:        reason,
		FundsSettled:  moneyString(fundsSettled),
		FundsExpected: moneyString(fundsExpected),
		FundsGap:      moneyString(fundsGap),
		FundsStatus:   fundsStatus,
	}
}

type classifyReconIn struct {
	BillAmount   decimal.Decimal
	LedgerAmount decimal.Decimal
	AmountGap    decimal.Decimal
	TokenGap     int64
	FundsStatus  string
	GapLimit     decimal.Decimal
}

// classifyRecon separates true integrity failures from post-issue spend drift.
// Drift: live ledger grew above the frozen bill while token + funds layers still reconcile.
func classifyRecon(in classifyReconIn) (status, reason string) {
	if in.FundsStatus == ReconMismatched {
		return ReconMismatched, "funds_mismatch"
	}
	if in.TokenGap != 0 {
		return ReconMismatched, "token_mismatch"
	}
	if in.AmountGap.GreaterThan(in.GapLimit) {
		// Statement freeze vs continuing period spend (common for prepaid mid-period locks).
		if in.LedgerAmount.GreaterThan(in.BillAmount) {
			return ReconDrifted, "period_spend_drift"
		}
		return ReconMismatched, "amount_mismatch"
	}
	if in.FundsStatus == ReconPending {
		return ReconPending, "funds_pending"
	}
	return ReconMatched, "matched"
}

// fundsRecon is the payment-ledger layer. Prepaid bills are statements: the cash
// already left at Charge time, so this layer is matched. Postpay compares settled
// bill payments with the original bill amount. Red-letter credits do not rewrite it.
func (s *Service) fundsRecon(ctx context.Context, b Bill) (settled, expected, gap decimal.Decimal, status string) {
	expected = b.TotalAmount
	if billNeedsCollection(b.BillingMode, b.TotalAmount) {
		_, credited := s.Store.ListAdjustments(ctx, b.BillNo)
		expected = netDue(b.TotalAmount, credited)
	}
	if expected.IsNegative() {
		expected = decimal.Zero
	}
	if !billNeedsCollection(b.BillingMode, b.TotalAmount) {
		return expected, expected, decimal.Zero, ReconMatched
	}
	paid, err := s.Store.SumSettledBillPayments(ctx, b.BillNo)
	if err != nil {
		return decimal.Zero, expected, expected, ReconPending
	}
	gap = paid.Sub(expected).Abs()
	switch {
	case gap.LessThanOrEqual(s.gapLimit()):
		status = ReconMatched
	case b.Status != BillPaid && paid.LessThanOrEqual(expected):
		status = ReconPending
	default:
		status = ReconMismatched
	}
	return paid, expected, gap, status
}

func (s *Service) AttachRecon(ctx context.Context, b *Bill) {
	if b == nil {
		return
	}
	b.Adjustments, b.AdjustmentTotal = s.Store.ListAdjustments(ctx, b.BillNo)
	b.Recon = s.computeRecon(ctx, *b)
	if b.Recon.Status != "" {
		b.ReconciliationStatus = b.Recon.Status
	}
	s.attachRatings(ctx, b)
}

func (s *Service) attachRatings(ctx context.Context, b *Bill) {
	if b == nil || s.Billing == nil || s.Billing.Store == nil || b.TenantID <= 0 || b.PeriodStart.IsZero() {
		return
	}
	rows, err := s.Billing.Store.ListRatingDetails(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	if err != nil {
		return
	}
	b.Ratings = rows
}

func billNeedsCollection(mode string, total decimal.Decimal) bool {
	return billCollects(mode, total, decimal.Zero)
}

// billCollects is the only receivable test: postpay, and still something to collect after red letters.
func billCollects(mode string, total, credited decimal.Decimal) bool {
	return strings.EqualFold(strings.TrimSpace(mode), "postpay") && netDue(total, credited).GreaterThan(decimal.Zero)
}

func (s *Service) CollectBill(ctx context.Context, billNo, psp string) (Payment, error) {
	billNo = strings.TrimSpace(billNo)
	b, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	if b.Status != BillBilled && b.Status != BillIssued && b.Status != BillOverdue {
		return Payment{}, ErrBillNotBilled
	}
	if !billNeedsCollection(b.BillingMode, b.TotalAmount) {
		return Payment{}, fmt.Errorf("%w: 预付账单核对已扣费用，不必再收款", ErrBillPaymentRequired)
	}
	_, credited := s.Store.ListAdjustments(ctx, b.BillNo)
	due := netDue(b.TotalAmount, credited)
	if !due.GreaterThan(decimal.Zero) {
		return Payment{}, fmt.Errorf("%w: 红字后没有剩余应收", ErrBillPaymentRequired)
	}
	if existing, err := s.Store.LatestBillPayment(ctx, b.BillNo); err == nil {
		if existing.Settled || existing.Amount.Sub(due).Abs().LessThanOrEqual(s.gapLimit()) {
			return s.decoratePayment(existing), nil
		}
		if !existing.Settled && existing.Status == PayCreated {
			if err := s.Store.UpdatePaymentAmount(ctx, existing.PaymentNo, due); err != nil {
				return Payment{}, err
			}
			existing.Amount = due
			return s.decoratePayment(existing), nil
		}
		return s.decoratePayment(existing), nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Payment{}, err
	}
	if err := s.checkUnverifiedLimit(due); err != nil {
		return Payment{}, err
	}
	chosen := s.choosePSP(psp)
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Payment{}, err
	}
	defer func() { _ = tx.Rollback() }()
	p := Payment{
		PaymentNo: "PAY" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		BillNo:    b.BillNo,
		TenantID:  b.TenantID,
		PSP:       chosen,
		Amount:    due,
		Currency:  b.Currency,
		Status:    PayCreated,
	}
	intent, err := s.providerFor(chosen).Charge(ctx, p)
	if err != nil {
		return Payment{}, err
	}
	if intent.PSP != "" {
		p.PSP = intent.PSP
	}
	if intent.Status != "" {
		p.Status = intent.Status
	}
	p.PSPTxnID = intent.PSPTxnID
	p.PayURL = intent.PayURL
	p.QRCode = intent.QRCode
	if err := s.Store.InsertPayment(ctx, tx, p); err != nil {
		return Payment{}, err
	}
	if err := tx.Commit(); err != nil {
		return Payment{}, err
	}
	out, err := s.Store.GetPayment(ctx, p.PaymentNo)
	if err != nil {
		return Payment{}, err
	}
	return s.decoratePayment(out), nil
}

func (s *Service) SettleBill(ctx context.Context, billNo string) (Bill, error) {
	billNo = strings.TrimSpace(billNo)
	b, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	if b.Status == BillPaid {
		return b, nil
	}
	if !billNeedsCollection(b.BillingMode, b.TotalAmount) {
		return Bill{}, fmt.Errorf("%w: 预付账单核对已扣费用，不必再收款", ErrBillPaymentRequired)
	}
	pay, err := s.Store.LatestBillPayment(ctx, b.BillNo)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Bill{}, fmt.Errorf("%w: 还没有收款，请稍后再付", ErrBillPaymentRequired)
		}
		return Bill{}, err
	}
	if pay.Settled && pay.Status == PayPaid {
		return s.MarkBillPaid(ctx, b.BillNo)
	}
	if err := s.finishPayment(ctx, pay.PaymentNo); err != nil {
		return Bill{}, err
	}
	out, err := s.Store.GetBill(ctx, b.BillNo)
	if err != nil {
		return Bill{}, err
	}
	return out, nil
}

func (s *Service) MarkBillPaid(ctx context.Context, billNo string) (Bill, error) {
	b, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	if b.Status == BillPaid {
		s.AttachRecon(ctx, &b)
		return b, nil
	}
	if b.Status != BillBilled && b.Status != BillIssued && b.Status != BillOverdue {
		return Bill{}, ErrBillNotBilled
	}
	if billNeedsCollection(b.BillingMode, b.TotalAmount) {
		_, credited := s.Store.ListAdjustments(ctx, b.BillNo)
		due := netDue(b.TotalAmount, credited)
		if due.GreaterThan(decimal.Zero) {
			paid, err := s.Store.SumSettledBillPayments(ctx, b.BillNo)
			if err != nil || paid.Add(s.gapLimit()).LessThan(due) {
				return Bill{}, fmt.Errorf("%w: 后付账单要先确认支付并到账，才能标成已支付", ErrBillPaymentRequired)
			}
		}
	}
	if err := s.Store.MarkBillPaid(ctx, billNo, s.now()); err != nil {
		return Bill{}, err
	}
	_ = s.restoreIfNoOverdue(ctx, b.TenantID)
	out, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return Bill{}, err
	}
	s.AttachRecon(ctx, &out)
	return out, nil
}

func CompareMoney(a, b, threshold decimal.Decimal) bool {
	return a.Sub(b).Abs().LessThanOrEqual(threshold)
}
