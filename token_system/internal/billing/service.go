package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"token_system/internal/usage"
)

type Service struct {
	Store          *Store
	Deductor       Deductor
	Now            func() time.Time
	HoldTTL        time.Duration
	AllowTestTopup bool
}

func NewService(store *Store) *Service {
	return &Service{
		Store:    store,
		Deductor: GiftBundleCash{},
		Now:      time.Now,
		HoldTTL:  2 * time.Minute,
	}
}

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) ttl() time.Duration {
	if s != nil && s.HoldTTL > 0 {
		return s.HoldTTL
	}
	return 2 * time.Minute
}

func (s *Service) deduct() Deductor {
	if s != nil && s.Deductor != nil {
		return s.Deductor
	}
	return CashOnly{}
}

type FreezeReq struct {
	TenantID         int64  `json:"tenant_id"`
	RequestID        string `json:"request_id"`
	Model            string `json:"model"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TTLSeconds       int64  `json:"ttl_seconds"`
}

type FreezeReply struct {
	HoldID       string `json:"hold_id"`
	CostEst      string `json:"cost_est"`
	PriceVersion int    `json:"price_version"`
	Currency     string `json:"currency"`
}

func (s *Service) Freeze(ctx context.Context, in FreezeReq) (FreezeReply, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	in.Model = strings.TrimSpace(in.Model)
	if in.TenantID <= 0 || in.RequestID == "" || in.Model == "" {
		return FreezeReply{}, fmt.Errorf("tenant_id, request_id and model are required")
	}
	if prev, err := s.Store.GetHoldByRequest(ctx, in.RequestID); err == nil {
		return FreezeReply{
			HoldID:   prev.HoldID,
			CostEst:  moneyString(prev.CostEst),
			Currency: DefaultCurrency,
		}, nil
	} else if !isNoRows(err) {
		return FreezeReply{}, err
	}

	price, err := s.Store.EffectivePrice(ctx, in.Model, s.now())
	if err != nil {
		if isNoRows(err) {
			return FreezeReply{}, ErrPriceUnavailable
		}
		return FreezeReply{}, err
	}
	if price.Status != PricePublished {
		return FreezeReply{}, ErrPriceUnavailable
	}
	if in.PromptTokens < 0 {
		in.PromptTokens = 0
	}
	if in.CompletionTokens < 0 {
		in.CompletionTokens = 0
	}
	if in.PromptTokens == 0 && in.CompletionTokens == 0 {
		in.PromptTokens = 1
	}
	costEst := EstimateCost(in.PromptTokens, in.CompletionTokens, price.Snapshot())
	if costEst.LessThanOrEqual(zero) {
		costEst = decimal.NewFromInt(0)
	}

	acct, err := s.Store.EnsureAccount(ctx, in.TenantID)
	if err != nil {
		return FreezeReply{}, err
	}
	if acct.Status != AccountActive {
		return FreezeReply{}, ErrAccountSuspended
	}
	mode, err := s.Store.TenantBillingMode(ctx, in.TenantID)
	if err != nil {
		return FreezeReply{}, err
	}
	room := FreezeCreditRoom(mode, acct.CreditLimit)

	ttl := s.ttl()
	if in.TTLSeconds > 0 {
		ttl = time.Duration(in.TTLSeconds) * time.Second
	}
	holdID := uuid.NewString()
	expireAt := s.now().Add(ttl)

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return FreezeReply{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// available is book balance; spendable = available - frozen. Postpay may use credit_limit as room.
	res, err := tx.ExecContext(ctx, `
		UPDATE accounts
		SET frozen_credit = frozen_credit + ?, version = version + 1
		WHERE account_id = ? AND status = ? AND available_credit - frozen_credit + ? >= ?`,
		costEst.StringFixed(8), acct.AccountID, AccountActive, room.StringFixed(8), costEst.StringFixed(8))
	if err != nil {
		return FreezeReply{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return FreezeReply{}, FreezeShortageErr(mode, acct.CreditLimit)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO holds (hold_id, account_id, tenant_id, request_id, model, cost_est, status, expire_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		holdID, acct.AccountID, in.TenantID, in.RequestID, in.Model, costEst.StringFixed(8), HoldActive, expireAt)
	if err != nil {
		if isDup(err) {
			if err := tx.Rollback(); err != nil {
				return FreezeReply{}, err
			}
			prev, getErr := s.Store.GetHoldByRequest(ctx, in.RequestID)
			if getErr != nil {
				return FreezeReply{}, getErr
			}
			return FreezeReply{HoldID: prev.HoldID, CostEst: moneyString(prev.CostEst), Currency: acct.Currency}, nil
		}
		return FreezeReply{}, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		acct.AccountID, in.TenantID, in.RequestID, holdID, LedgerHold, costEst.StringFixed(8), acct.Currency,
		in.PromptTokens, in.CompletionTokens, price.Version, LedgerConfirmed)
	if err != nil {
		if isDup(err) {
			if err := tx.Rollback(); err != nil {
				return FreezeReply{}, err
			}
			prev, getErr := s.Store.GetHoldByRequest(ctx, in.RequestID)
			if getErr != nil {
				return FreezeReply{}, getErr
			}
			return FreezeReply{HoldID: prev.HoldID, CostEst: moneyString(prev.CostEst), Currency: acct.Currency}, nil
		}
		return FreezeReply{}, err
	}
	if err := tx.Commit(); err != nil {
		return FreezeReply{}, err
	}
	return FreezeReply{
		HoldID:       holdID,
		CostEst:      moneyString(costEst),
		PriceVersion: price.Version,
		Currency:     acct.Currency,
	}, nil
}

type ReleaseReq struct {
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

func (s *Service) Release(ctx context.Context, in ReleaseReq) (bool, error) {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.RequestID == "" {
		return false, fmt.Errorf("request_id is required")
	}
	hold, err := s.Store.GetHoldByRequest(ctx, in.RequestID)
	if err != nil {
		if isNoRows(err) {
			return false, nil
		}
		return false, err
	}
	if hold.Status != HoldActive {
		return false, nil
	}
	status := HoldReleased
	if strings.EqualFold(in.Reason, "expired") {
		status = HoldExpired
	}
	return true, s.finishHold(ctx, hold, finishOpts{Status: status})
}

type ChargeReq struct {
	RequestID        string
	TenantID         int64
	Model            string
	PromptTokens     int64
	CompletionTokens int64
}

func (s *Service) Charge(ctx context.Context, in ChargeReq) error {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.RequestID == "" {
		return fmt.Errorf("request_id is required")
	}
	charged, err := s.Store.HasSettledCharge(ctx, in.RequestID)
	if err != nil {
		return err
	}
	if charged {
		return nil
	}
	hold, err := s.Store.GetHoldByRequest(ctx, in.RequestID)
	if err != nil {
		if isNoRows(err) {
			return nil
		}
		return err
	}
	if hold.Status != HoldActive {
		return nil
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = hold.Model
	}
	price, err := s.Store.EffectivePrice(ctx, model, hold.CreatedAt)
	if err != nil {
		if isNoRows(err) {
			price, err = s.Store.EffectivePrice(ctx, model, s.now())
		}
		if err != nil {
			if isNoRows(err) {
				return ErrPriceUnavailable
			}
			return err
		}
	}
	result := ComputeCharge(ChargeInput{
		PromptTokens:     in.PromptTokens,
		CompletionTokens: in.CompletionTokens,
	}, price.Snapshot(), hold.CostEst)
	return s.finishHold(ctx, hold, finishOpts{
		Status:       HoldReleased,
		CostReal:     result.CostReal,
		WriteCharge:  true,
		InTok:        in.PromptTokens,
		OutTok:       in.CompletionTokens,
		PriceVersion: price.Version,
		Capped:       result.Capped,
		RawCost:      result.CostReal.Add(result.Gap),
		Gap:          result.Gap,
	})
}

type finishOpts struct {
	Status       string
	CostReal     decimal.Decimal
	WriteCharge  bool
	InTok        int64
	OutTok       int64
	PriceVersion int
	Capped       bool
	RawCost      decimal.Decimal
	Gap          decimal.Decimal
}

func (s *Service) finishHold(ctx context.Context, hold Hold, opt finishOpts) error {
	nextStatus := opt.Status
	inTok, outTok := opt.InTok, opt.OutTok
	priceVersion := opt.PriceVersion
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	cash := decimal.Zero
	plan := DeductPlan{}
	if opt.WriteCharge {
		plan, err = s.deduct().Split(ctx, tx, hold.TenantID, opt.CostReal, s.now())
		if err != nil {
			return err
		}
		cash = plan.Cash
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE accounts
		SET available_credit = available_credit - ?,
		    frozen_credit = frozen_credit - ?,
		    version = version + 1
		WHERE account_id = ? AND frozen_credit >= ?`,
		cash.StringFixed(8), hold.CostEst.StringFixed(8), hold.AccountID, hold.CostEst.StringFixed(8))
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("account freeze mismatch for hold %s", hold.HoldID)
	}

	costReal := cash
	if opt.WriteCharge {
		costReal = opt.CostReal
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE holds SET status = ?, cost_real = ? WHERE hold_id = ? AND status = ?`,
		nextStatus, costReal.StringFixed(8), hold.HoldID, HoldActive)
	if err != nil {
		return err
	}

	acct, err := scanAccount(tx.QueryRowContext(ctx, accountSelect+` WHERE a.account_id = ?`, hold.AccountID))
	if err != nil {
		return err
	}

	if opt.WriteCharge {
		if err := insertSplitLedgers(ctx, tx, hold.AccountID, hold.TenantID, hold.RequestID, hold.HoldID, acct.Currency, inTok, outTok, priceVersion, plan); err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hold.AccountID, hold.TenantID, hold.RequestID, hold.HoldID, LedgerRelease, hold.CostEst.StringFixed(8),
		acct.Currency, inTok, outTok, priceVersion, LedgerConfirmed)
	if err != nil && !isDup(err) {
		return err
	}

	if opt.Capped {
		raw := opt.RawCost
		if raw.IsZero() {
			raw = costReal.Add(opt.Gap)
		}
		gap := opt.Gap
		if gap.IsZero() && raw.GreaterThan(hold.CostEst) {
			gap = raw.Sub(hold.CostEst)
		}
		_, _ = tx.ExecContext(ctx, `
			INSERT IGNORE INTO billing_anomaly (request_id, hold_id, tenant_id, cost_est, cost_real, gap, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			hold.RequestID, hold.HoldID, hold.TenantID,
			hold.CostEst.StringFixed(8), raw.StringFixed(8), gap.StringFixed(8), AnomalyPending)
	}

	return tx.Commit()
}

func insertSplitLedgers(ctx context.Context, tx *sql.Tx, accountID, tenantID int64, requestID, holdID, currency string, inTok, outTok int64, priceVersion int, plan DeductPlan) error {
	write := func(typ string, amt decimal.Decimal) error {
		if amt.LessThanOrEqual(zero) {
			return nil
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			accountID, tenantID, requestID, nullIfEmpty(holdID), typ, amt.StringFixed(8),
			currency, inTok, outTok, priceVersion, LedgerConfirmed)
		if err != nil && !isDup(err) {
			return err
		}
		return nil
	}
	if err := write(LedgerGiftCharge, plan.Gift); err != nil {
		return err
	}
	if err := write(LedgerBundleCharge, plan.Bundle); err != nil {
		return err
	}
	return write(LedgerCharge, plan.Cash)
}

func (s *Service) ChargeFromUsage(ctx context.Context, requestID string) error {
	fact, err := s.Store.UsageFact(ctx, requestID)
	if err != nil {
		if isNoRows(err) {
			return nil
		}
		return err
	}
	hold, err := s.Store.GetHoldByRequest(ctx, requestID)
	if err != nil {
		if !isNoRows(err) {
			return err
		}
		return s.chargeResourceUsage(ctx, requestID, fact)
	}
	kind, reason := settleFromUsage(fact, hold)
	switch kind {
	case settleRelease:
		_, err := s.Release(ctx, ReleaseReq{RequestID: requestID, Reason: reason})
		return err
	case settleCharge:
		return s.Charge(ctx, ChargeReq{
			RequestID:        requestID,
			TenantID:         hold.TenantID,
			Model:            fact.Model,
			PromptTokens:     fact.PromptTokens,
			CompletionTokens: fact.CompletionTokens,
		})
	default:
		return nil
	}
}

type usageSettle int

const (
	settleSkip usageSettle = iota
	settleCharge
	settleRelease
)

func usageStatusOK(code int) bool {
	return code >= 200 && code < 400
}

// settleFromUsage decides Charge vs Release from the usage event.
// Failed events never Charge. Incomplete 0-token events only Release.
// Client disconnect after 200 with captured tokens still Charges.
func settleFromUsage(fact UsageFact, hold Hold) (usageSettle, string) {
	if hold.Status != HoldActive {
		return settleSkip, ""
	}
	if !usageStatusOK(fact.StatusCode) {
		return settleRelease, "upstream_failed"
	}
	if fact.UsageIncomplete && fact.tokenCount() == 0 {
		return settleRelease, "usage_incomplete"
	}
	return settleCharge, ""
}

func (s *Service) chargeResourceUsage(ctx context.Context, requestID string, fact UsageFact) error {
	tenantID := fact.TenantID
	sku := strings.TrimSpace(fact.SKUCode)
	qty := 0.0
	if q, ok := usage.ParseQuantity(fact.Extra); ok {
		qty = q
	}
	if cu, ok := usage.ParseComputeUsage(fact.Extra); ok {
		if qty <= 0 {
			qty = cu.GPUSeconds
		}
		if tenantID <= 0 || sku == "" {
			var t int64
			var code sql.NullString
			qerr := s.Store.DB.QueryRowContext(ctx, `
				SELECT tenant_id, sku_code FROM resource_instance WHERE instance_id = ?`, cu.InstanceID).Scan(&t, &code)
			if qerr == nil {
				if tenantID <= 0 {
					tenantID = t
				}
				if sku == "" && code.Valid {
					sku = code.String
				}
			}
		}
	}
	if tenantID <= 0 || sku == "" {
		return nil
	}
	var mode string
	switch err := s.Store.DB.QueryRowContext(ctx, `SELECT billing_mode FROM resource_sku WHERE sku_code = ?`, sku).Scan(&mode); {
	case err == nil && mode == "subscription":
		return nil
	case err != nil && !isNoRows(err):
		return err
	}
	price, err := s.Store.EffectivePriceBySKU(ctx, sku, s.now())
	if err != nil {
		if isNoRows(err) {
			return nil
		}
		return err
	}
	if !price.HasUnit || price.UnitPrice.LessThanOrEqual(zero) {
		return nil
	}
	amt := ComputeUsageCost(qty, price.UnitPrice)
	if amt.LessThanOrEqual(zero) {
		return nil
	}
	return s.DirectCharge(ctx, DirectChargeReq{
		TenantID:     tenantID,
		RequestID:    usageChargeRequestID("compute", requestID),
		SKUCode:      sku,
		Kind:         "compute",
		Amount:       amt,
		PriceVersion: price.Version,
	})
}

type DirectChargeReq struct {
	TenantID     int64
	RequestID    string
	SKUCode      string
	Kind         string
	Amount       decimal.Decimal
	PriceVersion int
	Strict       bool
	CashOnly     bool
}

func (s *Service) DirectCharge(ctx context.Context, in DirectChargeReq) error {
	in.RequestID = strings.TrimSpace(in.RequestID)
	if in.TenantID <= 0 || in.RequestID == "" {
		return fmt.Errorf("tenant_id and request_id are required")
	}
	if in.Amount.LessThanOrEqual(zero) {
		return nil
	}
	charged, err := s.Store.HasSettledCharge(ctx, in.RequestID)
	if err != nil {
		return err
	}
	if charged {
		return nil
	}
	acct, err := s.Store.EnsureAccount(ctx, in.TenantID)
	if err != nil {
		return err
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var plan DeductPlan
	if in.CashOnly {
		plan = DeductPlan{Cash: in.Amount}
	} else {
		var err error
		plan, err = s.deduct().Split(ctx, tx, in.TenantID, in.Amount, s.now())
		if err != nil {
			return err
		}
	}
	cashNeed := plan.Cash
	if cashNeed.GreaterThan(zero) {
		res, err := tx.ExecContext(ctx, `
			UPDATE accounts
			SET available_credit = available_credit - ?, version = version + 1
			WHERE account_id = ? AND status = ? AND available_credit - frozen_credit >= ?`,
			cashNeed.StringFixed(8), acct.AccountID, AccountActive, cashNeed.StringFixed(8))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			if in.Strict {
				return ErrInsufficientBalance
			}
			spendable := acct.AvailableCredit.Sub(acct.FrozenCredit)
			if spendable.LessThanOrEqual(zero) {
				plan.Cash = zero
			} else if spendable.LessThan(cashNeed) {
				plan.Cash = spendable
				if _, err := tx.ExecContext(ctx, `
					UPDATE accounts SET available_credit = available_credit - ?, version = version + 1
					WHERE account_id = ?`, plan.Cash.StringFixed(8), acct.AccountID); err != nil {
					return err
				}
			}
			gap := in.Amount.Sub(plan.Total())
			if gap.GreaterThan(zero) {
				_, _ = tx.ExecContext(ctx, `
					INSERT IGNORE INTO billing_anomaly (request_id, hold_id, tenant_id, cost_est, cost_real, gap, status)
					VALUES (?, ?, ?, ?, ?, ?, ?)`,
					in.RequestID, in.RequestID, in.TenantID,
					plan.Total().StringFixed(8), in.Amount.StringFixed(8), gap.StringFixed(8), AnomalyPending)
			}
			if plan.Total().LessThanOrEqual(zero) {
				return tx.Commit()
			}
		}
	}
	if err := insertSplitLedgers(ctx, tx, acct.AccountID, in.TenantID, in.RequestID, "", acct.Currency, 0, 0, in.PriceVersion, plan); err != nil {
		return err
	}
	return tx.Commit()
}

type TopUpReq struct {
	TenantID int64
	Amount   decimal.Decimal
	RefNo    string
}

func (s *Service) TopUp(ctx context.Context, in TopUpReq) error {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.TopUpTx(ctx, tx, in); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) TopUpTx(ctx context.Context, tx *sql.Tx, in TopUpReq) error {
	in.RefNo = strings.TrimSpace(in.RefNo)
	if in.TenantID <= 0 || in.RefNo == "" {
		return fmt.Errorf("tenant_id and ref_no are required")
	}
	if in.Amount.LessThanOrEqual(zero) {
		return ErrInvalidAmount
	}
	acct, err := s.ensureAccountTx(ctx, tx, in.TenantID)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger WHERE request_id = ? AND type = ?`, in.RefNo, LedgerTopup).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE accounts SET available_credit = available_credit + ?, version = version + 1
		WHERE account_id = ?`, in.Amount.StringFixed(8), acct.AccountID)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return sql.ErrNoRows
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger (account_id, tenant_id, request_id, type, amount, currency, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		acct.AccountID, in.TenantID, in.RefNo, LedgerTopup, in.Amount.StringFixed(8), acct.Currency, LedgerConfirmed)
	if err != nil && isDup(err) {
		return nil
	}
	return err
}

type RefundReq struct {
	TenantID int64
	Amount   decimal.Decimal
	RefNo    string
}

func (s *Service) RefundTx(ctx context.Context, tx *sql.Tx, in RefundReq) error {
	in.RefNo = strings.TrimSpace(in.RefNo)
	if in.TenantID <= 0 || in.RefNo == "" {
		return fmt.Errorf("tenant_id and ref_no are required")
	}
	if in.Amount.LessThanOrEqual(zero) {
		return ErrInvalidAmount
	}
	acct, err := s.ensureAccountTx(ctx, tx, in.TenantID)
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger WHERE request_id = ? AND type = ?`, in.RefNo, LedgerRefund).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE accounts SET available_credit = available_credit - ?, version = version + 1
		WHERE account_id = ? AND available_credit >= ?`,
		in.Amount.StringFixed(8), acct.AccountID, in.Amount.StringFixed(8))
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrInsufficientBalance
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger (account_id, tenant_id, request_id, type, amount, currency, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		acct.AccountID, in.TenantID, in.RefNo, LedgerRefund, in.Amount.StringFixed(8), acct.Currency, LedgerConfirmed)
	if err != nil && isDup(err) {
		return nil
	}
	return err
}

func (s *Service) ensureAccountTx(ctx context.Context, tx *sql.Tx, tenantID int64) (Account, error) {
	cur := s.Store.tenantCurrency(ctx, tenantID)
	if _, err := tx.ExecContext(ctx, `
		INSERT IGNORE INTO accounts (tenant_id, currency, available_credit, frozen_credit, status, version)
		VALUES (?, ?, 0, 0, ?, 0)`, tenantID, cur, AccountActive); err != nil {
		return Account{}, err
	}
	return scanAccount(tx.QueryRowContext(ctx, accountSelect+` WHERE a.tenant_id = ?`, tenantID))
}

func (s *Service) TestTopup(ctx context.Context, tenantID int64, amountStr string) (Account, error) {
	if s == nil || !s.AllowTestTopup {
		return Account{}, ErrTestTopupDisabled
	}
	amount, err := parseMoney(amountStr)
	if err != nil {
		return Account{}, err
	}
	if amount.LessThanOrEqual(zero) {
		return Account{}, ErrInvalidAmount
	}
	acct, err := s.Store.EnsureAccount(ctx, tenantID)
	if err != nil {
		return Account{}, err
	}
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return Account{}, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `
		UPDATE accounts SET available_credit = available_credit + ?, version = version + 1
		WHERE account_id = ?`, amount.StringFixed(8), acct.AccountID)
	if err != nil {
		return Account{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Account{}, sql.ErrNoRows
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO billing_test_topup (account_id, tenant_id, amount, currency, memo)
		VALUES (?, ?, ?, ?, ?)`,
		acct.AccountID, tenantID, amount.StringFixed(8), acct.Currency, TestTopupMemo)
	if err != nil {
		return Account{}, err
	}
	if err := tx.Commit(); err != nil {
		return Account{}, err
	}
	return s.Store.GetAccount(ctx, acct.AccountID)
}

type PriceWrite struct {
	PublicModel string `json:"public_model"`
	SKUCode     string `json:"sku_code"`
	Currency    string `json:"currency"`
	InputPrice  string `json:"input_price"`
	OutputPrice string `json:"output_price"`
	UnitPrice   string `json:"unit_price"`
}

func (s *Service) CreateDraft(ctx context.Context, in PriceWrite) (PricePlan, error) {
	p, err := parsePriceWrite(in)
	if err != nil {
		return PricePlan{}, err
	}
	ver, err := s.Store.NextPriceVersion(ctx, p.PublicModel)
	if err != nil {
		return PricePlan{}, err
	}
	p.Version = ver
	id, err := s.Store.InsertDraft(ctx, p)
	if err != nil {
		return PricePlan{}, err
	}
	return s.Store.GetPrice(ctx, id)
}

func (s *Service) UpdateDraft(ctx context.Context, id int64, in PriceWrite) (PricePlan, error) {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return PricePlan{}, err
	}
	if cur.Status != PriceDraft {
		return PricePlan{}, ErrNotDraft
	}
	p, err := parsePriceWrite(in)
	if err != nil {
		return PricePlan{}, err
	}
	p.ID = id
	if err := s.Store.UpdateDraft(ctx, p); err != nil {
		return PricePlan{}, err
	}
	return s.Store.GetPrice(ctx, id)
}

func (s *Service) Publish(ctx context.Context, id int64, effectiveFrom time.Time) (PricePlan, error) {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return PricePlan{}, err
	}
	if cur.Status != PriceDraft {
		return PricePlan{}, ErrAlreadyPublished
	}
	if effectiveFrom.IsZero() {
		effectiveFrom = s.now()
	}
	if err := s.Store.PublishPrice(ctx, id, effectiveFrom); err != nil {
		return PricePlan{}, err
	}
	return s.Store.GetPrice(ctx, id)
}

func (s *Service) DeleteDraft(ctx context.Context, id int64) error {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return err
	}
	if cur.Status != PriceDraft {
		return ErrAlreadyPublished
	}
	return s.Store.DeleteDraft(ctx, id)
}

func (s *Service) Retire(ctx context.Context, id int64) (PricePlan, error) {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return PricePlan{}, err
	}
	if cur.Status != PricePublished {
		return PricePlan{}, ErrNotPublished
	}
	if err := s.Store.SetPriceStatus(ctx, id, PricePublished, PriceRetired); err != nil {
		return PricePlan{}, err
	}
	return s.Store.GetPrice(ctx, id)
}

func (s *Service) Restore(ctx context.Context, id int64) (PricePlan, error) {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return PricePlan{}, err
	}
	if cur.Status != PriceRetired {
		return PricePlan{}, ErrNotRetired
	}
	if err := s.Store.SetPriceStatus(ctx, id, PriceRetired, PricePublished); err != nil {
		return PricePlan{}, err
	}
	return s.Store.GetPrice(ctx, id)
}

func parsePriceWrite(in PriceWrite) (PricePlan, error) {
	model := strings.TrimSpace(in.PublicModel)
	sku := strings.TrimSpace(in.SKUCode)
	if model == "" {
		model = sku
	}
	if model == "" {
		return PricePlan{}, ErrInvalidModel
	}
	inPrice, err := parseMoney(in.InputPrice)
	if err != nil {
		return PricePlan{}, err
	}
	outPrice, err := parseMoney(in.OutputPrice)
	if err != nil {
		return PricePlan{}, err
	}
	cur := strings.ToUpper(strings.TrimSpace(in.Currency))
	if cur == "" {
		cur = DefaultCurrency
	}
	p := PricePlan{
		PublicModel: model,
		SKUCode:     strings.TrimSpace(in.SKUCode),
		Currency:    cur,
		InputPrice:  inPrice,
		OutputPrice: outPrice,
	}
	if strings.TrimSpace(in.UnitPrice) != "" {
		u, err := parseMoney(in.UnitPrice)
		if err != nil {
			return PricePlan{}, err
		}
		p.UnitPrice = u
		p.HasUnit = true
	}
	return p, nil
}

func (s *Service) CurrentEffective(ctx context.Context) ([]PricePlan, error) {
	all, err := s.Store.ListPrices(ctx, "", "")
	if err != nil {
		return nil, err
	}
	now := s.now()
	best := map[string]PricePlan{}
	for _, p := range all {
		if p.Status != PricePublished && p.Status != PriceRetired {
			continue
		}
		if !p.HasEffective || p.EffectiveFrom.After(now) {
			continue
		}
		key := p.PublicModel
		if strings.TrimSpace(p.SKUCode) != "" {
			key = p.SKUCode
		}
		prev, ok := best[key]
		if !ok || p.EffectiveFrom.After(prev.EffectiveFrom) || (p.EffectiveFrom.Equal(prev.EffectiveFrom) && p.Version > prev.Version) {
			best[key] = p
		}
		if p.PublicModel != key {
			if prevM, ok := best[p.PublicModel]; !ok || p.EffectiveFrom.After(prevM.EffectiveFrom) || (p.EffectiveFrom.Equal(prevM.EffectiveFrom) && p.Version > prevM.Version) {
				best[p.PublicModel] = p
			}
		}
	}
	out := make([]PricePlan, 0, len(best))
	for _, p := range best {
		if p.Status != PricePublished {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func MapRPCError(err error) (int, string) {
	switch {
	case err == nil:
		return 200, ""
	case errors.Is(err, ErrInsufficientBalance):
		return 402, err.Error()
	case errors.Is(err, ErrCreditLimitExceeded):
		return 403, err.Error()
	case errors.Is(err, ErrPriceUnavailable):
		return 503, err.Error()
	case errors.Is(err, ErrAccountSuspended):
		return 403, err.Error()
	case errors.Is(err, ErrNotDraft), errors.Is(err, ErrAlreadyPublished), errors.Is(err, ErrNotPublished), errors.Is(err, ErrNotRetired), errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrInvalidModel):
		return 400, err.Error()
	case errors.Is(err, ErrTestTopupDisabled):
		return 410, err.Error()
	default:
		return 500, err.Error()
	}
}
