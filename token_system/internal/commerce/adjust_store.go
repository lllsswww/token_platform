package commerce

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

func (s *Store) ListAdjustments(ctx context.Context, billNo string) ([]BillAdjustment, decimal.Decimal) {
	if s == nil || s.DB == nil || billNo == "" {
		return nil, decimal.Zero
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT adjustment_no, bill_no, tenant_id, amount, reason, invoice_status, created_at
		FROM billing_adjustment WHERE bill_no = ? ORDER BY created_at ASC, adjustment_no ASC`, billNo)
	if err != nil {
		fmt.Printf("bill adjustments %s: %v\n", billNo, err)
		return nil, decimal.Zero
	}
	defer rows.Close()
	out := make([]BillAdjustment, 0)
	total := decimal.Zero
	for rows.Next() {
		var adj BillAdjustment
		var amt string
		if err := rows.Scan(&adj.AdjustmentNo, &adj.BillNo, &adj.TenantID, &amt, &adj.Reason, &adj.InvoiceStatus, &adj.CreatedAt); err != nil {
			fmt.Printf("bill adjustments %s: %v\n", billNo, err)
			return out, total
		}
		adj.Amount = moneyOrZero(amt)
		total = total.Add(adj.Amount)
		out = append(out, adj)
	}
	return out, total
}

func zeroMoney(s string) string {
	if strings.TrimSpace(s) == "" {
		return "0"
	}
	return strings.TrimSpace(s)
}

func moneyOrZero(s string) decimal.Decimal {
	d, err := decimal.NewFromString(zeroMoney(s))
	if err != nil {
		return decimal.Zero
	}
	return d
}

func (s *Store) LockBill(ctx context.Context, tx *sql.Tx, billNo string) (Bill, error) {
	var b Bill
	var total string
	err := tx.QueryRowContext(ctx, `
		SELECT bill_no, tenant_id, total_amount, status, currency, period_start, period_end
		FROM billing_record WHERE bill_no = ? FOR UPDATE`, billNo).Scan(
		&b.BillNo, &b.TenantID, &total, &b.Status, &b.Currency, &b.PeriodStart, &b.PeriodEnd)
	if err != nil {
		return Bill{}, err
	}
	b.TotalAmount = moneyOrZero(total)
	if b.Currency == "" {
		b.Currency = DefaultCurrency
	}
	return b, nil
}

func (s *Store) SumAdjustmentsTx(ctx context.Context, tx *sql.Tx, billNo string) (decimal.Decimal, error) {
	var amt string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM billing_adjustment WHERE bill_no = ?`, billNo).Scan(&amt)
	if err != nil {
		return decimal.Zero, err
	}
	return moneyOrZero(amt), nil
}

func (s *Store) SumCashChargesTx(ctx context.Context, tx *sql.Tx, tenantID int64, start, end time.Time) (decimal.Decimal, error) {
	var amt string
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM ledger
		WHERE tenant_id = ? AND type = ? AND status = ? AND created_at >= ? AND created_at < ?`,
		tenantID, "CHARGE", "confirmed", start, end).Scan(&amt)
	if err != nil {
		return decimal.Zero, err
	}
	return moneyOrZero(amt), nil
}

func (s *Store) InsertAdjustmentWalletTx(ctx context.Context, tx *sql.Tx, tenantID int64, orderNo, currency string, amount decimal.Decimal, expire time.Time) error {
	cur := strings.ToUpper(strings.TrimSpace(currency))
	if cur == "" {
		cur = DefaultCurrency
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO credit_wallet (tenant_id, kind, order_no, remaining, currency, expire_at, status)
		VALUES (?, 'gift', ?, ?, ?, ?, 'active')`,
		tenantID, orderNo, amount.StringFixed(8), cur, expire)
	return err
}

func (s *Store) InsertAdjustment(ctx context.Context, tx *sql.Tx, adj BillAdjustment) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO billing_adjustment (adjustment_no, bill_no, tenant_id, amount, reason, invoice_status)
		VALUES (?, ?, ?, ?, ?, ?)`,
		adj.AdjustmentNo, adj.BillNo, adj.TenantID, adj.Amount.StringFixed(8), adj.Reason, InvoiceRed)
	return err
}

func (s *Store) UpdateBillInvoiceTx(ctx context.Context, tx *sql.Tx, billNo, status string) error {
	_, err := tx.ExecContext(ctx, `UPDATE billing_record SET invoice_status = ? WHERE bill_no = ?`, invoiceOrNone(status), billNo)
	return err
}

func (s *Store) UpdatePaymentAmount(ctx context.Context, paymentNo string, amount decimal.Decimal) error {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE payment_record SET amount = ? WHERE payment_no = ? AND settled = 0 AND status = ?`,
		amount.StringFixed(8), paymentNo, PayCreated)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) SumSettledBillPayments(ctx context.Context, billNo string) (decimal.Decimal, error) {
	if s == nil || s.DB == nil || billNo == "" {
		return decimal.Zero, nil
	}
	var amt string
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM payment_record
		WHERE bill_no = ? AND status = ? AND settled = 1`, billNo, PayPaid).Scan(&amt)
	if err != nil {
		return decimal.Zero, err
	}
	return moneyOrZero(amt), nil
}

func (s *Store) InsertCostBill(ctx context.Context, b CostBill) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO cost_bill (cost_bill_no, channel_id, period_start, period_end, currency, amount, reconciliation_status)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
		  amount = IF(reconciliation_status = 'pending', VALUES(amount), amount)`,
		b.CostBillNo, b.ChannelID, b.PeriodStart, b.PeriodEnd, b.Currency, b.Amount.StringFixed(8), ReconPending)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}
