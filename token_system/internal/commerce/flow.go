package commerce

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"token_system/internal/billing"
	"token_system/internal/catalog"
)

type CallbackAck struct {
	OK        bool   `json:"ok"`
	PaymentNo string `json:"payment_no,omitempty"`
	Settled   bool   `json:"settled"`
	Replay    bool   `json:"replay,omitempty"`
	Pending   bool   `json:"pending_settle,omitempty"`
}

func (s *Service) HandleCallback(ctx context.Context, psp string, in CallbackReq) (CallbackAck, error) {
	in.PSP = NormalizePSP(psp)
	prov := s.providerFor(in.PSP)
	result, err := prov.Callback(ctx, in)
	if err != nil {
		return CallbackAck{}, err
	}
	if strings.TrimSpace(result.PaymentNo) == "" {
		return CallbackAck{}, ErrPaymentSignInvalid
	}
	hash := sha256Hex(in.Body)
	_ = s.markCallbackMeta(ctx, result.PaymentNo, result.PSPTxnID, hash)

	ack := CallbackAck{OK: true, PaymentNo: result.PaymentNo}
	if !result.Paid && result.Status != PayPaid {
		return ack, nil
	}
	pay, err := s.HandlePaid(ctx, result.PaymentNo, result.PSPTxnID)
	if errors.Is(err, ErrPaymentIdempotentReplay) {
		ack.Settled = true
		ack.Replay = true
		return ack, nil
	}
	if err != nil {
		ack.Pending = true
		fmt.Printf("commerce callback settle payment=%s: %v\n", result.PaymentNo, err)
		return ack, nil
	}
	ack.Settled = pay.Settled || pay.Status == PayPaid
	return ack, nil
}

func (s *Service) SyncPayment(ctx context.Context, paymentNo string) (Payment, error) {
	paymentNo = strings.TrimSpace(paymentNo)
	if paymentNo == "" {
		return Payment{}, ErrNotFound
	}
	pay, err := s.Store.GetPayment(ctx, paymentNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	if pay.Settled && pay.Status == PayPaid {
		return s.decoratePayment(pay), ErrPaymentIdempotentReplay
	}
	result, err := s.providerFor(pay.PSP).Confirm(ctx, pay.PaymentNo)
	if err != nil {
		return Payment{}, err
	}
	if !result.Paid && result.Status != PayPaid {
		return s.decoratePayment(pay), nil
	}
	return s.HandlePaid(ctx, pay.PaymentNo, firstNonEmpty(result.PSPTxnID, pay.PSPTxnID))
}

// finishPayment settles a payment. Sandbox marks it paid immediately; live mode asks the channel.
func (s *Service) finishPayment(ctx context.Context, paymentNo string) error {
	var err error
	if s != nil && s.Sandbox {
		_, err = s.SandboxPay(ctx, paymentNo)
	} else {
		_, err = s.SyncPayment(ctx, paymentNo)
	}
	if errors.Is(err, ErrPaymentIdempotentReplay) {
		return nil
	}
	return err
}

func (s *Service) SandboxPay(ctx context.Context, paymentNo string) (Payment, error) {
	if s == nil || !s.Sandbox {
		return Payment{}, ErrNotFound
	}
	pay, err := s.Store.GetPayment(ctx, paymentNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	if hmac, ok := s.providerFor(pay.PSP).(*HMACProvider); ok {
		hmac.MarkPaid(pay.PaymentNo, "sandbox-"+pay.PaymentNo)
	}
	return s.HandlePaid(ctx, pay.PaymentNo, "sandbox-"+pay.PaymentNo)
}

func (s *Service) RecoverLostPayments(ctx context.Context) (int, error) {
	pays, err := s.Store.ListStaleOpenPayments(ctx, s.now().Add(-s.payTimeout()), 50)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range pays {
		if _, err := s.SyncPayment(ctx, p.PaymentNo); err != nil && !errors.Is(err, ErrPaymentIdempotentReplay) {
			fmt.Printf("commerce recover payment=%s: %v\n", p.PaymentNo, err)
			continue
		}
		n++
	}
	return n, nil
}

func (s *Service) HandlePaid(ctx context.Context, paymentNo, pspTxnID string) (Payment, error) {
	paymentNo = strings.TrimSpace(paymentNo)
	if paymentNo == "" {
		return Payment{}, ErrNotFound
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Payment{}, err
	}
	defer func() { _ = tx.Rollback() }()

	pay, err := s.Store.GetPaymentTx(ctx, tx, paymentNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	if pay.Settled && pay.Status == PayPaid {
		_ = tx.Rollback()
		out, _ := s.Store.GetPayment(ctx, paymentNo)
		return out, ErrPaymentIdempotentReplay
	}

	if _, _, resource, ok, err := s.Store.GetIdem(ctx, pay.PaymentNo, IdemPayment); err != nil {
		return Payment{}, err
	} else if ok && resource == pay.PaymentNo {
		fresh, getErr := s.Store.GetPaymentTx(ctx, tx, paymentNo)
		if getErr == nil && fresh.Settled {
			_ = tx.Rollback()
			return fresh, ErrPaymentIdempotentReplay
		}
	}

	var order Order
	var confirmedRecharge string
	var confirmedAmount string
	var confirmedTenant int64
	amount := pay.Amount
	if pay.RechargeNo != "" {
		r, err := s.Store.GetRechargeTx(ctx, tx, pay.RechargeNo)
		if err != nil {
			return Payment{}, wrapNotFound(err)
		}
		amount = r.Amount
		if err := s.settlePaymentTx(ctx, tx, pay, r.TenantID, amount, settleExtra{PSPTxnID: pspTxnID}); err != nil {
			return Payment{}, err
		}
		if r.Status == RechargeCreated {
			now := s.now()
			res, err := tx.ExecContext(ctx, `
				UPDATE recharge SET status = ?, confirmed_at = ?, payment_no = ? WHERE recharge_no = ? AND status = ?`,
				RechargeConfirmed, now, pay.PaymentNo, r.RechargeNo, RechargeCreated)
			if err != nil {
				return Payment{}, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				confirmedRecharge = r.RechargeNo
				confirmedTenant = r.TenantID
				confirmedAmount = r.Amount.StringFixed(4)
			}
		}
	} else if pay.OrderNo != "" {
		o, err := s.Store.GetOrderTx(ctx, tx, pay.OrderNo)
		if err != nil {
			return Payment{}, wrapNotFound(err)
		}
		order = o
		if o.Status == OrderClosed || pay.Status == PayFailed {
			return Payment{}, ErrOrderStatusInvalid
		}
		amount = balanceAmount(o)
		if err := s.settlePaymentTx(ctx, tx, pay, o.TenantID, amount, settleExtra{PSPTxnID: pspTxnID}); err != nil {
			return Payment{}, err
		}
		if o.Status == OrderCreated {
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
					return Payment{}, err
				}
			} else if _, err := tx.ExecContext(ctx, `
				UPDATE `+"`order`"+` SET status = ?, paid_at = ?
				WHERE order_no = ? AND status = ?`,
				next, now, o.OrderNo, OrderCreated); err != nil {
				return Payment{}, err
			}
		}
	} else if err := s.settlePaymentTx(ctx, tx, pay, pay.TenantID, amount, settleExtra{PSPTxnID: pspTxnID}); err != nil {
		return Payment{}, err
	}

	_ = s.Store.InsertIdem(ctx, tx, pay.PaymentNo, IdemPayment, PayPaid, "", pay.PaymentNo)
	if err := tx.Commit(); err != nil {
		return Payment{}, err
	}

	if confirmedRecharge != "" {
		s.emitRecharge(ctx, confirmedTenant, confirmedRecharge, confirmedAmount)
	}
	if pay.OrderNo != "" {
		s.afterOrderPaid(ctx, order)
	}
	if strings.TrimSpace(pay.BillNo) != "" {
		if _, err := s.MarkBillPaid(ctx, pay.BillNo); err != nil {
			fmt.Printf("commerce bill payment=%s: %v\n", pay.PaymentNo, err)
		}
	} else if pay.TenantID > 0 {
		_ = s.RestoreTenantAfterPayment(ctx, pay.TenantID)
	} else if pay.RechargeNo != "" || pay.OrderNo != "" {
		fresh, _ := s.Store.GetPayment(ctx, paymentNo)
		_ = s.RestoreTenantAfterPayment(ctx, fresh.TenantID)
	}
	out, err := s.Store.GetPayment(ctx, paymentNo)
	if err != nil {
		return Payment{}, err
	}
	return s.decoratePayment(out), nil
}

func (s *Service) afterOrderPaid(ctx context.Context, o Order) {
	out, err := s.Store.GetOrder(ctx, o.OrderNo)
	if err != nil {
		return
	}
	_ = s.bus().Publish(ctx, Event{
		Type:     EventOrderPaid,
		OrderNo:  out.OrderNo,
		TenantID: out.TenantID,
		Amount:   moneyString(out.TotalAmount),
		Currency: out.Currency,
		At:       s.now(),
	})
	if s.Catalog == nil || !isResourceOrder(out) {
		return
	}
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
}

func (s *Service) RefundPayment(ctx context.Context, paymentNo string) (Payment, error) {
	paymentNo = strings.TrimSpace(paymentNo)
	if paymentNo == "" {
		return Payment{}, ErrNotFound
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Payment{}, err
	}
	defer func() { _ = tx.Rollback() }()

	pay, err := s.Store.GetPaymentTx(ctx, tx, paymentNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	if pay.RefundStatus == RefundSuccess {
		_ = tx.Rollback()
		return s.Store.GetPayment(ctx, paymentNo)
	}
	if pay.RefundStatus == RefundUnsupported {
		return Payment{}, ErrRefundNotAllowed
	}
	if !pay.Settled || pay.Status != PayPaid {
		return Payment{}, ErrPaymentNotPaid
	}
	if pay.OrderNo != "" {
		o, err := s.Store.GetOrderTx(ctx, tx, pay.OrderNo)
		if err != nil {
			return Payment{}, wrapNotFound(err)
		}
		if isResourceOrder(o) {
			if _, err := tx.ExecContext(ctx, `
				UPDATE payment_record SET refund_status = ? WHERE payment_no = ?`,
				RefundUnsupported, pay.PaymentNo); err != nil {
				return Payment{}, err
			}
			if err := tx.Commit(); err != nil {
				return Payment{}, err
			}
			return Payment{}, ErrRefundNotAllowed
		}
	}

	refundNo := strings.TrimSpace(pay.RefundNo)
	if refundNo == "" {
		refundNo = "RFD" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE payment_record SET refund_no = ?, refund_status = ? WHERE payment_no = ?`,
		refundNo, RefundPending, pay.PaymentNo); err != nil {
		return Payment{}, err
	}
	if _, err := s.providerFor(pay.PSP).Refund(ctx, RefundCmd{
		PaymentNo: pay.PaymentNo,
		RefundNo:  refundNo,
		Amount:    pay.Amount.StringFixed(8),
		Currency:  pay.Currency,
	}); err != nil {
		_, _ = tx.ExecContext(ctx, `UPDATE payment_record SET refund_status = ? WHERE payment_no = ?`, RefundFailed, pay.PaymentNo)
		return Payment{}, err
	}
	if err := s.Billing.RefundTx(ctx, tx, billing.RefundReq{
		TenantID: pay.TenantID,
		Amount:   pay.Amount,
		RefNo:    refundNo,
	}); err != nil {
		return Payment{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE payment_record SET refund_status = ?, status = ? WHERE payment_no = ?`,
		RefundSuccess, PayRefunded, pay.PaymentNo); err != nil {
		return Payment{}, err
	}
	if strings.TrimSpace(pay.BillNo) != "" {
		if err := s.Store.ReopenPaidBill(ctx, tx, pay.BillNo); err != nil {
			return Payment{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Payment{}, err
	}
	return s.Store.GetPayment(ctx, paymentNo)
}

func (s *Service) GetPaymentView(ctx context.Context, paymentNo string) (Payment, error) {
	p, err := s.Store.GetPayment(ctx, paymentNo)
	if err != nil {
		return Payment{}, wrapNotFound(err)
	}
	return s.decoratePayment(p), nil
}

func (s *Service) ListPaymentViews(ctx context.Context, f ListFilter) ([]Payment, int, error) {
	items, total, err := s.Store.ListPayments(ctx, f)
	if err != nil {
		return nil, 0, err
	}
	for i := range items {
		items[i] = s.decoratePayment(items[i])
	}
	return items, total, nil
}

func (s *Service) markCallbackMeta(ctx context.Context, paymentNo, txnID, hash string) error {
	_, err := s.Store.DB.ExecContext(ctx, `
		UPDATE payment_record
		SET callback_received = 1, callback_at = ?, callback_payload_hash = ?, psp_txn_id = COALESCE(NULLIF(?, ''), psp_txn_id)
		WHERE payment_no = ?`,
		s.now(), nullIfEmpty(hash), txnID, paymentNo)
	return err
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
