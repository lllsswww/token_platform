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
)

// invoiceForStatus is used when generating a bill. E-invoice "issued" means a tax
// invoice was cut; a newly billed period stays none until RequestInvoice/FakeIssue.
func invoiceForStatus(status string) string {
	_ = status
	return InvoiceNone
}

func invoiceOrNone(status string) string {
	switch status {
	case InvoiceIssued, InvoiceRequested, InvoiceCredited, InvoiceRed, InvoicePartial:
		return status
	default:
		return InvoiceNone
	}
}

func invoiceAfterAdjustment(total, credited decimal.Decimal) string {
	if !credited.GreaterThan(decimal.Zero) {
		return InvoiceIssued
	}
	if total.GreaterThan(decimal.Zero) && credited.GreaterThanOrEqual(total) {
		return InvoiceRed
	}
	return InvoicePartial
}

func netDue(total, credited decimal.Decimal) decimal.Decimal {
	due := total.Sub(credited)
	if due.IsNegative() {
		return decimal.Zero
	}
	return due
}

// splitAdjustment returns cash first, then gift credit, so a red letter does not
// turn consumed gift or bundle into spendable cash.
func splitAdjustment(amount, cashCharges, alreadyCredited decimal.Decimal) (cash, wallet decimal.Decimal) {
	if amount.IsNegative() {
		amount = decimal.Zero
	}
	if cashCharges.IsNegative() {
		cashCharges = decimal.Zero
	}
	if alreadyCredited.IsNegative() {
		alreadyCredited = decimal.Zero
	}
	cashLeft := cashCharges.Sub(alreadyCredited)
	if cashLeft.IsNegative() {
		cashLeft = decimal.Zero
	}
	cash = amount
	if cash.GreaterThan(cashLeft) {
		cash = cashLeft
	}
	return cash, amount.Sub(cash)
}

func (s *Service) AdjustBill(ctx context.Context, billNo string, amount decimal.Decimal, reason string) (Bill, error) {
	billNo = strings.TrimSpace(billNo)
	reason = strings.TrimSpace(reason)
	if billNo == "" || reason == "" {
		return Bill{}, fmt.Errorf("%w: bill_no and reason are required", ErrInvalidAmount)
	}
	amount = amount.RoundBank(8)
	if amount.LessThanOrEqual(decimal.Zero) {
		return Bill{}, ErrInvalidAmount
	}
	if len([]rune(reason)) > 255 {
		return Bill{}, fmt.Errorf("%w: reason is too long", ErrInvalidAmount)
	}
	if s.Billing == nil {
		return Bill{}, fmt.Errorf("billing is not configured")
	}
	b, err := s.Store.GetBill(ctx, billNo)
	if err != nil {
		return Bill{}, wrapNotFound(err)
	}
	if !billAmountLocked(b.Status) {
		return Bill{}, ErrBillNotBilled
	}
	no := "ADJ" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if len(no) > 64 {
		no = no[:64]
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Bill{}, err
	}
	defer func() { _ = tx.Rollback() }()
	locked, err := s.Store.LockBill(ctx, tx, b.BillNo)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Bill{}, ErrNotFound
		}
		return Bill{}, err
	}
	if !billAmountLocked(locked.Status) {
		return Bill{}, ErrBillNotBilled
	}
	credited, err := s.Store.SumAdjustmentsTx(ctx, tx, locked.BillNo)
	if err != nil {
		return Bill{}, err
	}
	if credited.Add(amount).GreaterThan(locked.TotalAmount) {
		return Bill{}, ErrAdjustmentExceedsBill
	}
	cashCharges, err := s.Store.SumCashChargesTx(ctx, tx, locked.TenantID, locked.PeriodStart, locked.PeriodEnd)
	if err != nil {
		return Bill{}, err
	}
	cashPart, walletPart := splitAdjustment(amount, cashCharges, credited)
	if cashPart.GreaterThan(decimal.Zero) {
		if err := s.Billing.TopUpTx(ctx, tx, billing.TopUpReq{
			TenantID: locked.TenantID,
			Amount:   cashPart,
			RefNo:    no,
		}); err != nil {
			return Bill{}, err
		}
	}
	if walletPart.GreaterThan(decimal.Zero) {
		expire := s.now().Add(90 * 24 * time.Hour)
		if err := s.Store.InsertAdjustmentWalletTx(ctx, tx, locked.TenantID, no, locked.Currency, walletPart, expire); err != nil {
			return Bill{}, err
		}
	}
	b = locked
	if err := s.Store.InsertAdjustment(ctx, tx, BillAdjustment{
		AdjustmentNo:  no,
		BillNo:        b.BillNo,
		TenantID:      b.TenantID,
		Amount:        amount,
		Reason:        reason,
		InvoiceStatus: InvoiceRed,
	}); err != nil {
		return Bill{}, err
	}
	if err := s.Store.UpdateBillInvoiceTx(ctx, tx, b.BillNo, invoiceAfterAdjustment(b.TotalAmount, credited.Add(amount))); err != nil {
		return Bill{}, err
	}
	if err := tx.Commit(); err != nil {
		return Bill{}, err
	}
	out, err := s.Store.GetBill(ctx, b.BillNo)
	if err != nil {
		return Bill{}, err
	}
	if !billCollects(out.BillingMode, out.TotalAmount, credited.Add(amount)) {
		if err := s.Store.ReleaseStatementBill(ctx, out.BillNo); err != nil {
			return Bill{}, err
		}
		if err := s.restoreIfNoOverdue(ctx, out.TenantID); err != nil {
			return Bill{}, err
		}
		out, err = s.Store.GetBill(ctx, out.BillNo)
		if err != nil {
			return Bill{}, err
		}
	}
	return s.withRecon(ctx, out), nil
}

type CostBill struct {
	CostBillNo  string
	ChannelID   int64
	PeriodStart time.Time
	PeriodEnd   time.Time
	Currency    string
	Amount      decimal.Decimal
}

func (s *Service) GenerateCostBills(ctx context.Context, asOf time.Time) (int, error) {
	if s == nil || s.Billing == nil || s.Billing.Store == nil || s.Store == nil {
		return 0, nil
	}
	n := 0
	for _, p := range ClosedPeriodsToIssue(asOf, CycleMonthly, s.loc()) {
		rows, err := s.Billing.Store.SumUpstreamCostByChannel(ctx, p.Start, p.End)
		if err != nil {
			return n, err
		}
		for _, row := range rows {
			if row.Amount.LessThanOrEqual(decimal.Zero) {
				continue
			}
			cur := row.Currency
			if cur == "" {
				cur = DefaultCurrency
			}
			inserted, err := s.Store.InsertCostBill(ctx, CostBill{
				CostBillNo:  fmt.Sprintf("CB-%d-%s", row.ChannelID, p.Start.Format("200601")),
				ChannelID:   row.ChannelID,
				PeriodStart: p.Start,
				PeriodEnd:   p.End,
				Currency:    cur,
				Amount:      row.Amount,
			})
			if err != nil {
				return n, err
			}
			if inserted {
				n++
			}
		}
	}
	return n, nil
}
