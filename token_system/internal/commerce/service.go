package commerce

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/observe"
)

type Service struct {
	Store     *Store
	Billing   *billing.Service
	Catalog   *catalog.Service
	Provider  PaymentProvider
	Bus       Bus
	Now       func() time.Time
	Loc       *time.Location
	Threshold decimal.Decimal
	Alerts    *observe.Alerts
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
	if s != nil && s.Provider != nil {
		return s.Provider
	}
	return ManualProvider{}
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
	hash := hashBody(fmt.Sprintf("%d|%s|%s", in.TenantID, amount.StringFixed(8), cur))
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
		PSP:        PSPManual,
		Amount:     amount,
		Currency:   cur,
		Status:     PayCreated,
	}
	intent, err := s.provider().Charge(ctx, p)
	if err != nil {
		return Recharge{}, err
	}
	if intent.PSP != "" {
		p.PSP = intent.PSP
	}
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
	return s.Store.GetRecharge(ctx, r.RechargeNo)
}

func (s *Service) ConfirmRecharge(ctx context.Context, rechargeNo string) (Recharge, error) {
	rechargeNo = strings.TrimSpace(rechargeNo)
	if rechargeNo == "" {
		return Recharge{}, ErrNotFound
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Recharge{}, err
	}
	defer func() { _ = tx.Rollback() }()

	r, err := s.Store.GetRechargeTx(ctx, tx, rechargeNo)
	if err != nil {
		return Recharge{}, wrapNotFound(err)
	}
	if r.Status == RechargeConfirmed {
		_ = tx.Rollback()
		return s.Store.GetRecharge(ctx, rechargeNo)
	}
	if r.Status != RechargeCreated {
		return Recharge{}, ErrRechargeStatusInvalid
	}
	pay, err := s.Store.FindOpenPayment(ctx, tx, r.RechargeNo, "")
	if err != nil {
		return Recharge{}, wrapNotFound(err)
	}
	if err := s.settlePaymentTx(ctx, tx, pay, r.TenantID, r.Amount); err != nil {
		return Recharge{}, err
	}
	now := s.now()
	if _, err := tx.ExecContext(ctx, `
		UPDATE recharge SET status = ?, confirmed_at = ?, payment_no = ? WHERE recharge_no = ? AND status = ?`,
		RechargeConfirmed, now, pay.PaymentNo, r.RechargeNo, RechargeCreated); err != nil {
		return Recharge{}, err
	}
	if err := tx.Commit(); err != nil {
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
	IdemKey  string        `json:"idem_key"`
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
	items, total, err := s.buildOrderItems(ctx, in)
	if err != nil {
		return Order{}, err
	}
	hash := hashBody(fmt.Sprintf("%d|%s|%s|%d|%s", in.TenantID, total.StringFixed(8), cur, in.BundleID, itemHash(items)))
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
		Items:       items,
	}
	if err := s.Store.InsertOrder(ctx, tx, o); err != nil {
		return Order{}, err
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

func (s *Service) buildOrderItems(ctx context.Context, in CreateOrderIn) ([]OrderItem, decimal.Decimal, error) {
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
			return nil, decimal.Zero, fmt.Errorf("catalog is not configured")
		}
		plan, err := s.Catalog.PreviewPlan(ctx, codes, in.BundleID)
		if err != nil {
			return nil, decimal.Zero, err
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
		return items, total, nil
	}
	amount, err := parseMoney(in.Amount)
	if err != nil {
		return nil, decimal.Zero, err
	}
	if amount.LessThanOrEqual(decimal.Zero) {
		return nil, decimal.Zero, ErrInvalidAmount
	}
	return []OrderItem{{
		SKUCode:   SKUBalance,
		Quantity:  decimal.NewFromInt(1),
		UnitPrice: amount,
		Amount:    amount,
	}}, amount, nil
}

func itemHash(items []OrderItem) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s:%s:%s", it.SKUCode, it.Quantity.String(), it.Amount.StringFixed(8)))
	}
	return strings.Join(parts, ",")
}

func (s *Service) PayOrder(ctx context.Context, orderNo, idemKey string) (Order, error) {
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
	p := Payment{
		PaymentNo: "PAY" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		OrderNo:   o.OrderNo,
		TenantID:  o.TenantID,
		PSP:       PSPManual,
		Amount:    o.TotalAmount,
		Currency:  o.Currency,
		Status:    PayCreated,
	}
	intent, err := s.provider().Charge(ctx, p)
	if err != nil {
		return Order{}, err
	}
	if intent.PSP != "" {
		p.PSP = intent.PSP
	}
	if err := s.Store.InsertPayment(ctx, tx, p); err != nil {
		return Order{}, err
	}
	if idemKey != "" {
		hash := hashBody(orderNo + "|" + p.PaymentNo)
		_ = s.Store.InsertIdem(ctx, tx, idemKey, IdemPayment, PayCreated, hash, p.PaymentNo)
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	return s.Store.GetOrder(ctx, orderNo)
}

func (s *Service) ConfirmOrder(ctx context.Context, orderNo string) (Order, error) {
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
	if o.Status == OrderPaid || o.Status == OrderCompleted {
		_ = tx.Rollback()
		return s.Store.GetOrder(ctx, orderNo)
	}
	if o.Status != OrderCreated {
		return Order{}, ErrOrderStatusInvalid
	}
	pay, err := s.Store.FindOpenPayment(ctx, tx, "", o.OrderNo)
	if isNoRows(err) {
		latest, latestErr := s.Store.GetLatestPaymentTx(ctx, tx, "", o.OrderNo)
		if latestErr == nil && latest.Status == PayPaid {
			pay = latest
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
			if _, err := s.provider().Charge(ctx, pay); err != nil {
				return Order{}, err
			}
			if err := s.Store.InsertPayment(ctx, tx, pay); err != nil {
				return Order{}, err
			}
		}
	} else if err != nil {
		return Order{}, wrapNotFound(err)
	}
	if err := s.settlePaymentTx(ctx, tx, pay, o.TenantID, balanceAmount(o)); err != nil {
		return Order{}, err
	}
	now := s.now()
	next := OrderCompleted
	if isResourceOrder(o) {
		next = OrderPaid
	}
	if next == OrderCompleted {
		if _, err := tx.ExecContext(ctx, `
			UPDATE `+"`order`"+` SET status = ?, paid_at = ?, completed_at = ?
			WHERE order_no = ? AND status = ?`,
			next, now, now, o.OrderNo, OrderCreated); err != nil {
			return Order{}, err
		}
	} else {
		if _, err := tx.ExecContext(ctx, `
			UPDATE `+"`order`"+` SET status = ?, paid_at = ?
			WHERE order_no = ? AND status = ?`,
			next, now, o.OrderNo, OrderCreated); err != nil {
			return Order{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Order{}, err
	}
	out, err := s.Store.GetOrder(ctx, orderNo)
	if err != nil {
		return Order{}, err
	}
	_ = s.bus().Publish(ctx, Event{
		Type:     EventOrderPaid,
		OrderNo:  out.OrderNo,
		TenantID: out.TenantID,
		Amount:   moneyString(out.TotalAmount),
		Currency: out.Currency,
		At:       now,
	})
	if s.Catalog != nil && isResourceOrder(out) {
		plan := make([]catalog.PlanItem, 0, len(out.Items))
		for _, it := range out.Items {
			if strings.EqualFold(it.SKUCode, SKUBalance) {
				continue
			}
			plan = append(plan, catalog.PlanItem{
				SKUID:       it.SKUID,
				SKUCode:     it.SKUCode,
				Quantity:    it.Quantity,
				UnitPrice:   it.UnitPrice,
				Amount:      it.Amount,
				OrderItemID: it.ID,
			})
		}
		if err := s.Catalog.HandleOrderPaid(ctx, catalog.PaidOrder{
			OrderNo:  out.OrderNo,
			TenantID: out.TenantID,
			Items:    plan,
		}); err != nil {
			fmt.Printf("commerce provision order=%s: %v\n", out.OrderNo, err)
		}
		out, _ = s.Store.GetOrder(ctx, orderNo)
	}
	return out, nil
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
	o, err := s.Store.GetOrder(ctx, orderNo)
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
	if _, err := s.Store.DB.ExecContext(ctx, `
		UPDATE `+"`order`"+` SET status = ?, closed_at = ?, close_reason = ? WHERE order_no = ? AND status = ?`,
		OrderClosed, now, reason, orderNo, OrderCreated); err != nil {
		return Order{}, err
	}
	return s.Store.GetOrder(ctx, orderNo)
}

func (s *Service) settlePaymentTx(ctx context.Context, tx *sql.Tx, pay Payment, tenantID int64, amount decimal.Decimal) error {
	if pay.Status == PayPaid && pay.Settled {
		return nil
	}
	if pay.Status != PayCreated {
		return ErrOrderStatusInvalid
	}
	if _, err := s.provider().Confirm(ctx, pay.PaymentNo); err != nil {
		return err
	}
	now := s.now()
	res, err := tx.ExecContext(ctx, `
		UPDATE payment_record
		SET status = ?, settled = 1, paid_at = ?
		WHERE payment_no = ? AND status = ?`,
		PayPaid, now, pay.PaymentNo, PayCreated)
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
		if strings.EqualFold(strings.TrimSpace(it.SKUCode), SKUBalance) || strings.TrimSpace(it.SKUCode) == "" {
			sum = sum.Add(it.Amount)
		} else {
			resource = true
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
	start, end, err := ParsePeriod(in.Period, s.loc())
	if err != nil {
		return Bill{}, err
	}
	idemKey := fmt.Sprintf("bill:%d:%s", in.TenantID, start.Format("200601"))
	hash := hashBody(idemKey)
	if rec, err := s.reuseIdem(ctx, idemKey, IdemBillJob, hash); err != nil {
		return Bill{}, err
	} else if rec != "" {
		existing, getErr := s.Store.GetBill(ctx, rec)
		if getErr == nil {
			if existing.Status == BillBilled || existing.Status == BillPaid {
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
	b := Bill{
		BillNo:               billNo(in.TenantID, start),
		TenantID:             in.TenantID,
		BillingCycle:         CycleMonthly,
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
		InvoiceStatus:        InvoiceNone,
		Lines:                make([]BillLine, 0, len(byModel)),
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
		if existing.Status == BillBilled || existing.Status == BillPaid {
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
	out, err := s.Store.GetBill(ctx, b.BillNo)
	if err != nil {
		return Bill{}, err
	}
	return s.withRecon(ctx, out), nil
}

func (s *Service) withRecon(ctx context.Context, b Bill) Bill {
	if b.BillNo == "" {
		return b
	}
	b.Recon = s.ReconcileBill(ctx, b.BillNo)
	b.ReconciliationStatus = b.Recon.Status
	return b
}

func (s *Service) GenerateClosedMonths(ctx context.Context, asOf time.Time) (int, error) {
	ids, err := s.Billing.Store.ListTenantIDs(ctx)
	if err != nil {
		return 0, err
	}
	start, _ := PreviousMonth(asOf, s.loc())
	period := start.Format("2006-01")
	n := 0
	for _, id := range ids {
		tokenCost, computeCost, storageCost, networkCost, _, err := s.Billing.Store.SumChargesByKind(ctx, id, start, start.AddDate(0, 1, 0))
		if err != nil {
			return n, err
		}
		if tokenCost.Add(computeCost).Add(storageCost).Add(networkCost).LessThanOrEqual(decimal.Zero) {
			if _, err := s.Store.GetBillByPeriod(ctx, id, start); err == nil {
				continue
			}
			continue
		}
		if _, err := s.GenerateBill(ctx, GenerateBillIn{TenantID: id, Period: period}); err != nil {
			return n, err
		}
		n++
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
	if snap.Status == ReconMismatched {
		fmt.Printf("commerce recon mismatched bill=%s tenant=%d amount_gap=%s token_gap=%d\n",
			b.BillNo, b.TenantID, snap.AmountGap, snap.TokenGap)
		if s.Alerts != nil {
			s.Alerts.Put(ctx, observe.Alert{
				ID:       "recon:" + b.BillNo,
				Severity: "red",
				Title:    "对账失败",
				Detail:   "bill " + b.BillNo + " mismatched",
				Source:   "billing",
			})
		}
	}
	return snap
}

func (s *Service) computeRecon(ctx context.Context, b Bill) ReconSnapshot {
	ledgerAmt, ledgerTok, _ := s.Billing.Store.SumCharges(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	usageTok, usageReq, _ := s.Billing.Store.SumUsage(ctx, b.TenantID, b.PeriodStart, b.PeriodEnd)
	amtGap := ledgerAmt.Sub(b.TotalAmount).Abs()
	tokGap := ledgerTok - usageTok
	if tokGap < 0 {
		tokGap = -tokGap
	}
	status := ReconMatched
	if amtGap.GreaterThan(s.gapLimit()) {
		status = ReconMismatched
	}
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
	}
}

func (s *Service) AttachRecon(ctx context.Context, b *Bill) {
	if b == nil {
		return
	}
	b.Recon = s.computeRecon(ctx, *b)
	if b.Recon.Status != "" {
		b.ReconciliationStatus = b.Recon.Status
	}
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
	if b.Status != BillBilled {
		return Bill{}, ErrBillNotBilled
	}
	if err := s.Store.MarkBillPaid(ctx, billNo, s.now()); err != nil {
		return Bill{}, err
	}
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
