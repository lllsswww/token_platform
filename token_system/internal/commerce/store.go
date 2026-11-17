package commerce

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type Store struct {
	DB *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

func (s *Store) TenantBillingMode(ctx context.Context, tenantID int64) (string, error) {
	var mode sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT billing_mode FROM tenant WHERE id = ?`, tenantID).Scan(&mode)
	if err != nil {
		return "", err
	}
	if !mode.Valid || strings.TrimSpace(mode.String) == "" {
		return "prepaid", nil
	}
	return strings.ToLower(strings.TrimSpace(mode.String)), nil
}

func (s *Store) TenantCurrency(ctx context.Context, tenantID int64) (string, error) {
	var cur sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT settlement_currency FROM tenant WHERE id = ?`, tenantID).Scan(&cur)
	if err != nil {
		return "", err
	}
	if !cur.Valid || strings.TrimSpace(cur.String) == "" {
		return DefaultCurrency, nil
	}
	return strings.ToUpper(strings.TrimSpace(cur.String)), nil
}

func (s *Store) TenantCycle(ctx context.Context, tenantID int64) (string, error) {
	var cycle sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT billing_cycle FROM tenant WHERE id = ?`, tenantID).Scan(&cycle)
	if err != nil {
		return "", err
	}
	return NormalizeInvoiceCycle(cycle.String), nil
}

type TenantCycleRow struct {
	ID    int64
	Cycle string
}

func (s *Store) ListTenantCycles(ctx context.Context) ([]TenantCycleRow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, IFNULL(billing_cycle, 'monthly') FROM tenant ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TenantCycleRow, 0)
	for rows.Next() {
		var row TenantCycleRow
		if err := rows.Scan(&row.ID, &row.Cycle); err != nil {
			return nil, err
		}
		row.Cycle = NormalizeInvoiceCycle(row.Cycle)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) InsertRecharge(ctx context.Context, tx *sql.Tx, r Recharge) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO recharge (recharge_no, tenant_id, amount, currency, status, payment_no)
		VALUES (?, ?, ?, ?, ?, ?)`,
		r.RechargeNo, r.TenantID, r.Amount.StringFixed(8), r.Currency, r.Status, nullIfEmpty(r.PaymentNo))
	return err
}

func (s *Store) GetRecharge(ctx context.Context, no string) (Recharge, error) {
	r, err := scanRecharge(s.DB.QueryRowContext(ctx, rechargeSelect+` WHERE r.recharge_no = ?`, no))
	if err != nil {
		return Recharge{}, err
	}
	s.attachRechargePayment(ctx, &r)
	return r, nil
}

func (s *Store) GetRechargeTx(ctx context.Context, tx *sql.Tx, no string) (Recharge, error) {
	return scanRecharge(tx.QueryRowContext(ctx, rechargeSelect+` WHERE r.recharge_no = ? FOR UPDATE`, no))
}

func (s *Store) ListRecharges(ctx context.Context, f ListFilter) ([]Recharge, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "r.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		where = append(where, "r.status = ?")
		args = append(args, f.Status)
	}
	// Same window as ListOrders: created_at, both ends inclusive.
	if !f.From.IsZero() {
		where = append(where, "r.created_at >= ?")
		args = append(args, f.From.UTC())
	}
	if !f.To.IsZero() {
		where = append(where, "r.created_at <= ?")
		args = append(args, f.To.UTC())
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM recharge r WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, rechargeSelect+` WHERE `+clause+` ORDER BY r.created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Recharge, 0)
	for rows.Next() {
		r, err := scanRecharge(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	for i := range out {
		s.attachRechargePayment(ctx, &out[i])
	}
	return out, total, nil
}

func (s *Store) InsertOrder(ctx context.Context, tx *sql.Tx, o Order) error {
	var bundle any
	if o.BundleID > 0 {
		bundle = o.BundleID
	}
	compose := 0
	if o.Compose {
		compose = 1
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO `+"`order`"+` (order_no, tenant_id, order_type, total_amount, currency, status, bundle_id, compose)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		o.OrderNo, o.TenantID, o.OrderType, o.TotalAmount.StringFixed(8), o.Currency, o.Status, bundle, compose)
	if err != nil {
		return err
	}
	for _, it := range o.Items {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO order_item (order_no, sku_code, sku_id, quantity, unit_price, amount)
			VALUES (?, ?, ?, ?, ?, ?)`,
			o.OrderNo, it.SKUCode, nullInt64(it.SKUID), it.Quantity.String(), it.UnitPrice.StringFixed(8), it.Amount.StringFixed(8)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetOrder(ctx context.Context, no string) (Order, error) {
	o, err := scanOrder(s.DB.QueryRowContext(ctx, orderSelect+` WHERE o.order_no = ?`, no))
	if err != nil {
		return Order{}, err
	}
	items, err := s.listItems(ctx, s.DB, no)
	if err != nil {
		return Order{}, err
	}
	o.Items = items
	pays, err := s.listPaymentsByOrder(ctx, s.DB, no)
	if err != nil {
		return Order{}, err
	}
	o.Payments = pays
	labeled := []Order{o}
	if err := s.attachOrderBundles(ctx, labeled); err != nil {
		return Order{}, err
	}
	return labeled[0], nil
}

func (s *Store) GetOrderTx(ctx context.Context, tx *sql.Tx, no string) (Order, error) {
	o, err := scanOrder(tx.QueryRowContext(ctx, orderSelect+` WHERE o.order_no = ? FOR UPDATE`, no))
	if err != nil {
		return Order{}, err
	}
	items, err := s.listItems(ctx, tx, no)
	if err != nil {
		return Order{}, err
	}
	o.Items = items
	return o, nil
}

func (s *Store) ListOrders(ctx context.Context, f ListFilter) ([]Order, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "o.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		where = append(where, "o.status = ?")
		args = append(args, f.Status)
	}
	if !f.From.IsZero() {
		where = append(where, "o.created_at >= ?")
		args = append(args, f.From.UTC())
	}
	if !f.To.IsZero() {
		where = append(where, "o.created_at <= ?")
		args = append(args, f.To.UTC())
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+"`order`"+` o WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, orderSelect+` WHERE `+clause+` ORDER BY o.created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Order, 0)
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, o)
	}
	for i := range out {
		items, err := s.listItems(ctx, s.DB, out[i].OrderNo)
		if err != nil {
			return nil, 0, err
		}
		out[i].Items = items
		pays, err := s.listPaymentsByOrder(ctx, s.DB, out[i].OrderNo)
		if err != nil {
			return nil, 0, err
		}
		out[i].Payments = pays
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := s.attachOrderBundles(ctx, out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *Store) InsertPayment(ctx context.Context, tx *sql.Tx, p Payment) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO payment_record (payment_no, recharge_no, order_no, bill_no, tenant_id, psp, amount, currency, status, callback_received, settled, psp_txn_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.PaymentNo, nullIfEmpty(p.RechargeNo), nullIfEmpty(p.OrderNo), nullIfEmpty(p.BillNo), p.TenantID, p.PSP,
		p.Amount.StringFixed(8), p.Currency, p.Status, boolToInt(p.CallbackReceived), boolToInt(p.Settled), nullIfEmpty(p.PSPTxnID))
	return err
}

func (s *Store) GetPayment(ctx context.Context, no string) (Payment, error) {
	return scanPayment(s.DB.QueryRowContext(ctx, paymentSelect+` WHERE payment_no = ?`, no))
}

func (s *Store) GetPaymentTx(ctx context.Context, tx *sql.Tx, no string) (Payment, error) {
	return scanPayment(tx.QueryRowContext(ctx, paymentSelect+` WHERE payment_no = ? FOR UPDATE`, no))
}

func (s *Store) GetLatestPaymentTx(ctx context.Context, tx *sql.Tx, rechargeNo, orderNo string) (Payment, error) {
	q := paymentSelect + ` WHERE 1=1`
	args := []any{}
	if rechargeNo != "" {
		q += ` AND recharge_no = ?`
		args = append(args, rechargeNo)
	}
	if orderNo != "" {
		q += ` AND order_no = ?`
		args = append(args, orderNo)
	}
	q += ` ORDER BY created_at DESC LIMIT 1 FOR UPDATE`
	return scanPayment(tx.QueryRowContext(ctx, q, args...))
}

func (s *Store) FindOpenPayment(ctx context.Context, tx *sql.Tx, rechargeNo, orderNo string) (Payment, error) {
	q := paymentSelect + ` WHERE status IN (?, ?)`
	args := []any{PayCreated, PayPaying}
	if rechargeNo != "" {
		q += ` AND recharge_no = ?`
		args = append(args, rechargeNo)
	}
	if orderNo != "" {
		q += ` AND order_no = ?`
		args = append(args, orderNo)
	}
	q += ` ORDER BY created_at DESC LIMIT 1 FOR UPDATE`
	return scanPayment(tx.QueryRowContext(ctx, q, args...))
}

// LookupOpenOrderPayment reads an unsettled order payment without locking it.
// PayOrder already holds the order row, so the callback can keep locking the payment first.
func (s *Store) LookupOpenOrderPayment(ctx context.Context, tx *sql.Tx, orderNo string) (Payment, error) {
	return scanPayment(tx.QueryRowContext(ctx, paymentSelect+`
		WHERE order_no = ? AND settled = 0 AND status IN (?, ?)
		ORDER BY created_at DESC LIMIT 1`, orderNo, PayCreated, PayPaying))
}

func (s *Store) ListPayments(ctx context.Context, f ListFilter) ([]Payment, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, strings.ToUpper(strings.TrimSpace(f.Status)))
	}
	if f.PSP != "" {
		where = append(where, "psp = ?")
		args = append(args, NormalizePSP(f.PSP))
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM payment_record WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, paymentSelect+` WHERE `+clause+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Payment, 0)
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

func (s *Store) ListStaleOpenPayments(ctx context.Context, olderThan time.Time, limit int) ([]Payment, error) {
	if limit < 1 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, paymentSelect+`
		WHERE status IN (?, ?) AND settled = 0 AND created_at <= ?
		ORDER BY created_at ASC LIMIT ?`, PayCreated, PayPaying, olderThan, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Payment, 0)
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) attachRechargePayment(ctx context.Context, r *Recharge) {
	if r == nil || strings.TrimSpace(r.PaymentNo) == "" {
		return
	}
	p, err := s.GetPayment(ctx, r.PaymentNo)
	if err != nil {
		return
	}
	r.Payment = &p
}

func (s *Store) InsertIdem(ctx context.Context, tx *sql.Tx, key, typ, status, hash, resource string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO idempotency_record (idem_key, idem_type, biz_status, request_body_hash, resource_no)
		VALUES (?, ?, ?, ?, ?)`, key, typ, status, nullIfEmpty(hash), nullIfEmpty(resource))
	return err
}

func (s *Store) GetIdem(ctx context.Context, key, typ string) (status, hash, resource string, ok bool, err error) {
	var st, h, res sql.NullString
	err = s.DB.QueryRowContext(ctx, `
		SELECT biz_status, request_body_hash, resource_no
		FROM idempotency_record WHERE idem_key = ? AND idem_type = ?`, key, typ).Scan(&st, &h, &res)
	if err == sql.ErrNoRows {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	return st.String, h.String, res.String, true, nil
}

func (s *Store) GetBill(ctx context.Context, no string) (Bill, error) {
	b, err := scanBill(s.DB.QueryRowContext(ctx, billSelect+` WHERE b.bill_no = ?`, no))
	if err != nil {
		return Bill{}, err
	}
	lines, err := s.listBillLines(ctx, no)
	if err != nil {
		return Bill{}, err
	}
	b.Lines = lines
	return b, nil
}

func (s *Store) GetBillByPeriod(ctx context.Context, tenantID int64, start time.Time) (Bill, error) {
	b, err := scanBill(s.DB.QueryRowContext(ctx, billSelect+` WHERE b.tenant_id = ? AND b.period_start = ?`, tenantID, start))
	if err != nil {
		return Bill{}, err
	}
	lines, err := s.listBillLines(ctx, b.BillNo)
	if err != nil {
		return Bill{}, err
	}
	b.Lines = lines
	return b, nil
}

func (s *Store) ListBills(ctx context.Context, f ListFilter) ([]Bill, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "b.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		where = append(where, "b.status = ?")
		args = append(args, f.Status)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM billing_record b WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, billSelect+` WHERE `+clause+` ORDER BY b.period_start DESC, b.tenant_id ASC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Bill, 0)
	for rows.Next() {
		b, err := scanBill(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, rows.Err()
}

func (s *Store) InsertBill(ctx context.Context, tx *sql.Tx, b Bill) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO billing_record (
			bill_no, tenant_id, billing_cycle, period_start, period_end, currency,
			token_cost, compute_cost, storage_cost, network_cost, total_amount,
			status, due_at, reconciliation_status, invoice_status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.BillNo, b.TenantID, b.BillingCycle, b.PeriodStart, b.PeriodEnd, b.Currency,
		b.TokenCost.StringFixed(8), b.ComputeCost.StringFixed(8), b.StorageCost.StringFixed(8), b.NetworkCost.StringFixed(8),
		b.TotalAmount.StringFixed(8), b.Status, nullTime(b.HasDue, b.DueAt), b.ReconciliationStatus, invoiceOrNone(b.InvoiceStatus))
	if err != nil {
		return err
	}
	for _, ln := range b.Lines {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO billing_record_line (bill_no, model, request_count, total_tokens, token_cost)
			VALUES (?, ?, ?, ?, ?)`,
			b.BillNo, ln.Model, ln.RequestCount, ln.TotalTokens, ln.TokenCost.StringFixed(8)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) UpdateBillRecon(ctx context.Context, billNo, status string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE billing_record SET reconciliation_status = ? WHERE bill_no = ?`, status, billNo)
	return err
}

func (s *Store) MarkBillPaid(ctx context.Context, billNo string, at time.Time) error {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE billing_record SET status = ?, paid_at = ? WHERE bill_no = ? AND status IN (?, ?, ?)`,
		BillPaid, at, billNo, BillBilled, BillIssued, BillOverdue)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrBillNotBilled
	}
	return nil
}

func (s *Store) MarkBillOverdue(ctx context.Context, billNo string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE billing_record SET status = ?, overdue_at = ? WHERE bill_no = ? AND status IN (?, ?) AND total_amount = total_amount`,
		BillOverdue, at, billNo, BillBilled, BillIssued)
	return err
}

const receivableBillWhere = `
	b.status IN (?, ?, ?)
	AND b.due_at IS NOT NULL
	AND b.paid_at IS NULL
	AND IFNULL(t.billing_mode, 'prepaid') = 'postpay'
	AND b.total_amount - IFNULL(a.credited, 0) > 0`

const receivableBillFrom = `
	FROM billing_record b
	JOIN tenant t ON t.id = b.tenant_id
	LEFT JOIN (
		SELECT bill_no, COALESCE(SUM(amount), 0) AS credited
		FROM billing_adjustment
		GROUP BY bill_no
	) a ON a.bill_no = b.bill_no`

func (s *Store) ListUnpaidIssuedBills(ctx context.Context) ([]UnpaidBill, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT b.bill_no, b.tenant_id, b.due_at, b.status
		`+receivableBillFrom+`
		WHERE `+receivableBillWhere,
		BillBilled, BillIssued, BillOverdue)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UnpaidBill, 0)
	for rows.Next() {
		var b UnpaidBill
		var due sql.NullTime
		if err := rows.Scan(&b.BillNo, &b.TenantID, &due, &b.Status); err != nil {
			return nil, err
		}
		if due.Valid {
			b.DueAt = due.Time
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) LatestBillNo(ctx context.Context, tenantID int64) (string, error) {
	var no string
	err := s.DB.QueryRowContext(ctx, `
		SELECT bill_no FROM billing_record WHERE tenant_id = ? ORDER BY period_start DESC, id DESC LIMIT 1`, tenantID).Scan(&no)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return no, err
}

func (s *Store) CountUnpaidOverdue(ctx context.Context, tenantID int64, now time.Time) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*)
		`+receivableBillFrom+`
		WHERE b.tenant_id = ? AND b.due_at < ? AND `+receivableBillWhere,
		tenantID, now, BillBilled, BillIssued, BillOverdue).Scan(&n)
	return n, err
}

func (s *Store) ReleaseNonReceivableBills(ctx context.Context) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE billing_record b
		JOIN tenant t ON t.id = b.tenant_id
		LEFT JOIN (
			SELECT bill_no, COALESCE(SUM(amount), 0) AS credited
			FROM billing_adjustment
			GROUP BY bill_no
		) a ON a.bill_no = b.bill_no
		SET b.status = IF(b.status = ?, ?, b.status),
		    b.due_at = NULL,
		    b.overdue_at = NULL
		WHERE b.paid_at IS NULL
		  AND b.status IN (?, ?, ?)
		  AND (
		    IFNULL(t.billing_mode, 'prepaid') <> 'postpay'
		    OR b.total_amount - IFNULL(a.credited, 0) <= 0
		  )`,
		BillOverdue, BillBilled, BillBilled, BillIssued, BillOverdue)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) ReleaseStatementBill(ctx context.Context, billNo string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE billing_record
		SET status = IF(status = ?, ?, status), due_at = NULL, overdue_at = NULL
		WHERE bill_no = ? AND paid_at IS NULL AND status IN (?, ?, ?)`,
		BillOverdue, BillBilled, billNo, BillBilled, BillIssued, BillOverdue)
	return err
}

func (s *Store) ListArrearsTenantIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM tenant
		WHERE status IN (?, ?) AND status_reason = ?`,
		TenantGracePeriod, TenantSuspended, ReasonArrears)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) GetTenantArrears(ctx context.Context, tenantID int64) (TenantArrearsState, error) {
	var st TenantArrearsState
	var days sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, status, IFNULL(status_reason, ''), grace_days FROM tenant WHERE id = ?`, tenantID).
		Scan(&st.ID, &st.Status, &st.StatusReason, &days)
	if err != nil {
		return TenantArrearsState{}, err
	}
	if st.Status == "disabled" {
		st.Status = TenantSuspended
	}
	if days.Valid {
		st.GraceDays = int(days.Int64)
	} else {
		st.GraceDays = -1
	}
	return st, nil
}

func (s *Store) SetTenantArrears(ctx context.Context, tenantID int64, status, reason string, graceUntil *time.Time) error {
	var until any
	if graceUntil != nil && !graceUntil.IsZero() {
		until = *graceUntil
	}
	var reasonArg any
	if reason != "" {
		reasonArg = reason
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE tenant SET status = ?, status_reason = ?, grace_until = ? WHERE id = ?`,
		status, reasonArg, until, tenantID)
	return err
}

func (s *Store) ListTokenHashesByTenant(ctx context.Context, tenantID int64) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT token_hash FROM token WHERE tenant_id = ?`, tenantID)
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

func (s *Store) listBillLines(ctx context.Context, billNo string) ([]BillLine, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT model, request_count, total_tokens, token_cost
		FROM billing_record_line WHERE bill_no = ? ORDER BY token_cost DESC`, billNo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BillLine, 0)
	for rows.Next() {
		var ln BillLine
		var amt string
		if err := rows.Scan(&ln.Model, &ln.RequestCount, &ln.TotalTokens, &amt); err != nil {
			return nil, err
		}
		ln.TokenCost = dec(amt)
		out = append(out, ln)
	}
	return out, rows.Err()
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *Store) listItems(ctx context.Context, q queryer, orderNo string) ([]OrderItem, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, order_no, sku_code, sku_id, quantity, unit_price, amount, resource_instance_id
		FROM order_item WHERE order_no = ? ORDER BY id ASC`, orderNo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]OrderItem, 0)
	for rows.Next() {
		var it OrderItem
		var qty, unit, amt string
		var skuID sql.NullInt64
		var inst sql.NullString
		if err := rows.Scan(&it.ID, &it.OrderNo, &it.SKUCode, &skuID, &qty, &unit, &amt, &inst); err != nil {
			return nil, err
		}
		if skuID.Valid {
			it.SKUID = skuID.Int64
		}
		if inst.Valid {
			it.ResourceInstanceID = inst.String
		}
		it.Quantity = dec(qty)
		it.UnitPrice = dec(unit)
		it.Amount = dec(amt)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Store) listPaymentsByOrder(ctx context.Context, q queryer, orderNo string) ([]Payment, error) {
	rows, err := q.QueryContext(ctx, paymentSelect+` WHERE order_no = ? ORDER BY created_at ASC`, orderNo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Payment, 0)
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const rechargeSelect = `
	SELECT r.recharge_no, r.tenant_id, IFNULL(t.name, ''), r.amount, r.currency, r.status,
	       IFNULL(r.payment_no, ''), r.confirmed_at, r.created_at, r.updated_at
	FROM recharge r
	LEFT JOIN tenant t ON t.id = r.tenant_id`

const orderSelect = `
	SELECT o.order_no, o.tenant_id, IFNULL(t.name, ''), o.order_type, o.total_amount, o.currency, o.status,
	       o.paid_at, o.completed_at, o.closed_at, IFNULL(o.close_reason, ''), IFNULL(o.bundle_id, 0), IFNULL(o.compose, 0),
	       o.created_at, o.updated_at
	FROM ` + "`order`" + ` o
	LEFT JOIN tenant t ON t.id = o.tenant_id`

const paymentSelect = `
	SELECT payment_no, IFNULL(recharge_no, ''), IFNULL(order_no, ''), IFNULL(bill_no, ''), tenant_id, psp, amount, currency,
	       status, callback_received, settled, paid_at, IFNULL(psp_txn_id, ''), IFNULL(callback_payload_hash, ''),
	       callback_at, IFNULL(refund_no, ''), IFNULL(refund_status, ''), created_at, updated_at
	FROM payment_record`

const billSelect = `
	SELECT b.bill_no, b.tenant_id, IFNULL(t.name, ''), b.billing_cycle, b.period_start, b.period_end, b.currency,
	       b.token_cost, b.compute_cost, b.storage_cost, b.network_cost, b.total_amount, b.status,
	       b.paid_at, b.reconciliation_status, b.invoice_status, b.created_at, b.updated_at,
	       b.due_at, b.overdue_at, IFNULL(t.billing_mode, 'prepaid')
	FROM billing_record b
	LEFT JOIN tenant t ON t.id = b.tenant_id`

type scanner interface {
	Scan(dest ...any) error
}

func scanRecharge(sc scanner) (Recharge, error) {
	var r Recharge
	var confirm sql.NullTime
	var amt string
	err := sc.Scan(&r.RechargeNo, &r.TenantID, &r.TenantName, &amt, &r.Currency, &r.Status,
		&r.PaymentNo, &confirm, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return Recharge{}, err
	}
	r.Amount = dec(amt)
	if confirm.Valid {
		r.ConfirmedAt = confirm.Time
		r.HasConfirm = true
	}
	return r, nil
}

func scanOrder(sc scanner) (Order, error) {
	var o Order
	var paid, completed, closed sql.NullTime
	var amt string
	var compose int
	err := sc.Scan(&o.OrderNo, &o.TenantID, &o.TenantName, &o.OrderType, &amt, &o.Currency, &o.Status,
		&paid, &completed, &closed, &o.CloseReason, &o.BundleID, &compose, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return Order{}, err
	}
	o.Compose = compose == 1
	o.TotalAmount = dec(amt)
	if paid.Valid {
		o.PaidAt = paid.Time
		o.HasPaid = true
	}
	if completed.Valid {
		o.CompletedAt = completed.Time
		o.HasComplete = true
	}
	if closed.Valid {
		o.ClosedAt = closed.Time
		o.HasClosed = true
	}
	return o, nil
}

func (s *Store) attachOrderBundles(ctx context.Context, orders []Order) error {
	ids := make([]int64, 0)
	seen := map[int64]struct{}{}
	for _, o := range orders {
		if o.BundleID <= 0 {
			continue
		}
		if _, ok := seen[o.BundleID]; ok {
			continue
		}
		seen[o.BundleID] = struct{}{}
		ids = append(ids, o.BundleID)
	}
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT b.id, b.name, IFNULL(sc.name, '')
		FROM bundle b
		LEFT JOIN bundle_scenario sc ON sc.code = b.scenario_code
		WHERE b.id IN (`+strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	type label struct {
		name     string
		scenario string
	}
	found := map[int64]label{}
	for rows.Next() {
		var id int64
		var row label
		if err := rows.Scan(&id, &row.name, &row.scenario); err != nil {
			return err
		}
		found[id] = row
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range orders {
		if orders[i].BundleID <= 0 {
			continue
		}
		row, ok := found[orders[i].BundleID]
		if !ok {
			orders[i].BundleName = "套餐"
			continue
		}
		orders[i].BundleName = row.name
		orders[i].ScenarioName = row.scenario
	}
	return nil
}

func (s *Store) LatestBillPayment(ctx context.Context, billNo string) (Payment, error) {
	return scanPayment(s.DB.QueryRowContext(ctx, paymentSelect+` WHERE bill_no = ? ORDER BY created_at DESC LIMIT 1`, billNo))
}

func (s *Store) SettledBillPayment(ctx context.Context, billNo string) (Payment, error) {
	return scanPayment(s.DB.QueryRowContext(ctx, paymentSelect+`
		WHERE bill_no = ? AND settled = 1 AND status = ?
		ORDER BY paid_at DESC LIMIT 1`, billNo, PayPaid))
}

func (s *Store) ReopenPaidBill(ctx context.Context, tx *sql.Tx, billNo string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE billing_record SET status = ?, paid_at = NULL
		WHERE bill_no = ? AND status = ?`, BillBilled, billNo, BillPaid)
	return err
}

func scanPayment(sc scanner) (Payment, error) {
	var p Payment
	var amt string
	var cb, settled int
	var paid, callbackAt sql.NullTime
	err := sc.Scan(&p.PaymentNo, &p.RechargeNo, &p.OrderNo, &p.BillNo, &p.TenantID, &p.PSP, &amt, &p.Currency,
		&p.Status, &cb, &settled, &paid, &p.PSPTxnID, &p.CallbackPayloadHash, &callbackAt,
		&p.RefundNo, &p.RefundStatus, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return Payment{}, err
	}
	p.Amount = dec(amt)
	p.CallbackReceived = cb != 0
	p.Settled = settled != 0
	if paid.Valid {
		p.PaidAt = paid.Time
		p.HasPaid = true
	}
	if callbackAt.Valid {
		p.CallbackAt = callbackAt.Time
		p.HasCallbackAt = true
	}
	return p, nil
}

func scanBill(sc scanner) (Bill, error) {
	var b Bill
	var token, compute, storage, network, total string
	var paid, due, overdue sql.NullTime
	err := sc.Scan(&b.BillNo, &b.TenantID, &b.TenantName, &b.BillingCycle, &b.PeriodStart, &b.PeriodEnd, &b.Currency,
		&token, &compute, &storage, &network, &total, &b.Status, &paid, &b.ReconciliationStatus, &b.InvoiceStatus,
		&b.CreatedAt, &b.UpdatedAt, &due, &overdue, &b.BillingMode)
	if err != nil {
		return Bill{}, err
	}
	b.TokenCost = dec(token)
	b.ComputeCost = dec(compute)
	b.StorageCost = dec(storage)
	b.NetworkCost = dec(network)
	b.TotalAmount = dec(total)
	if paid.Valid {
		b.PaidAt = paid.Time
		b.HasPaid = true
	}
	if due.Valid {
		b.DueAt = due.Time
		b.HasDue = true
	}
	if overdue.Valid {
		b.OverdueAt = overdue.Time
		b.HasOverdue = true
	}
	return b, nil
}

func hashBody(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func nullIfEmpty(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func nullTime(ok bool, t time.Time) any {
	if !ok || t.IsZero() {
		return nil
	}
	return t
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nullInt64(n int64) any {
	if n <= 0 {
		return nil
	}
	return n
}

func dec(s string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return decimal.Zero
	}
	return d
}

func isDup(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
}

func isNoRows(err error) bool {
	return err == sql.ErrNoRows
}

func wrapNotFound(err error) error {
	if isNoRows(err) {
		return ErrNotFound
	}
	return err
}
