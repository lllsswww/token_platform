package billing

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
	TokenID          int64  `json:"token_id"`
	RequestID        string `json:"request_id"`
	Model            string `json:"model"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	Quantity         int64  `json:"quantity,omitempty"`
	BillUnit         string `json:"bill_unit,omitempty"`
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

	price, err := s.Store.EffectivePrice(ctx, in.Model, in.TenantID, s.now())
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
	mediaUnit := normalizeMediaUnit(price.BillUnit)
	reqUnit := normalizeMediaUnit(in.BillUnit)
	if reqUnit != "" && reqUnit != mediaUnit {
		return FreezeReply{}, ErrPriceUnavailable
	}
	if mediaUnit != "" {
		if !price.HasUnit || !price.UnitPrice.GreaterThan(zero) {
			return FreezeReply{}, ErrPriceUnavailable
		}
		if in.Quantity < 1 {
			in.Quantity = 1
		}
	} else if in.PromptTokens == 0 && in.CompletionTokens == 0 {
		in.PromptTokens = 1
	}
	profile, err := s.Store.RatingProfile(ctx, in.TenantID)
	if err != nil {
		if isNoRows(err) {
			return FreezeReply{}, ErrPriceUnavailable
		}
		return FreezeReply{}, err
	}
	acct, err := s.Store.EnsureAccount(ctx, in.TenantID)
	if err != nil {
		return FreezeReply{}, err
	}
	if acct.Status != AccountActive {
		return FreezeReply{}, ErrAccountSuspended
	}
	if !strings.EqualFold(acct.Currency, profile.SettlementCurrency) {
		return FreezeReply{}, ErrPriceUnavailable
	}
	fx, err := s.resolveFX(ctx, price.Currency, profile.SettlementCurrency, s.now())
	if err != nil {
		return FreezeReply{}, err
	}
	loc, err := loadLocation(profile.Timezone)
	if err != nil {
		return FreezeReply{}, ErrPriceUnavailable
	}
	periodStart, _ := periodBounds(s.now(), profile.BillingCycle, loc)
	settled, err := s.Store.ReadSettled(ctx, in.TenantID, in.Model, periodStart)
	if err != nil {
		return FreezeReply{}, err
	}
	var costEst decimal.Decimal
	if mediaUnit != "" {
		costEst = mediaAmount(price.UnitPrice, in.Quantity, fx.Rate)
	} else {
		rated, err := ComputeCharge(ChargeInput{
			PromptTokens:     in.PromptTokens,
			CompletionTokens: in.CompletionTokens,
			OccurredAt:       s.now(),
			Timezone:         profile.Timezone,
		}, s.ratedSnapshot(ctx, price, s.now()), fx, settled, zero, false)
		if err != nil {
			return FreezeReply{}, err
		}
		costEst = rated.CostReal
	}
	if costEst.LessThan(zero) {
		costEst = zero
	}

	mode, err := s.Store.TenantBillingMode(ctx, in.TenantID)
	if err != nil {
		return FreezeReply{}, err
	}
	room := FreezeCreditRoom(mode, acct.CreditLimit)

	if err := s.CheckBudgets(ctx, in.TenantID, in.TokenID, costEst); err != nil {
		return FreezeReply{}, err
	}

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

	var available, frozen, status string
	if err := tx.QueryRowContext(ctx, `
		SELECT status, available_credit, frozen_credit
		FROM accounts WHERE account_id = ? FOR UPDATE`, acct.AccountID).Scan(&status, &available, &frozen); err != nil {
		return FreezeReply{}, err
	}
	if status != AccountActive {
		return FreezeReply{}, ErrAccountSuspended
	}
	spendable := dec(available).Sub(dec(frozen))
	giftReserved, cashFreeze, err := reserveForHold(ctx, tx, holdID, in.TenantID, acct.Currency, costEst, spendable, room, s.now())
	if errors.Is(err, errCoverShort) {
		return FreezeReply{}, FreezeShortageErr(mode, acct.CreditLimit)
	}
	if err != nil {
		return FreezeReply{}, err
	}
	if cashFreeze.GreaterThan(zero) {
		res, err := tx.ExecContext(ctx, `
			UPDATE accounts
			SET frozen_credit = frozen_credit + ?, version = version + 1
			WHERE account_id = ? AND status = ? AND available_credit - frozen_credit + ? >= ?`,
			cashFreeze.StringFixed(8), acct.AccountID, AccountActive, room.StringFixed(8), cashFreeze.StringFixed(8))
		if err != nil {
			return FreezeReply{}, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return FreezeReply{}, FreezeShortageErr(mode, acct.CreditLimit)
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO holds (hold_id, account_id, tenant_id, token_id, request_id, model, cost_est, gift_reserved, status, expire_at, price_plan_id, exchange_rate_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		holdID, acct.AccountID, in.TenantID, nullID(in.TokenID), in.RequestID, in.Model, costEst.StringFixed(8), giftReserved.StringFixed(8), HoldActive, expireAt,
		price.ID, nullID(fx.ID))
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
		INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, price_plan_id, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		acct.AccountID, in.TenantID, in.RequestID, holdID, LedgerHold, cashFreeze.StringFixed(8), acct.Currency,
		in.PromptTokens, in.CompletionTokens, price.Version, price.ID, LedgerConfirmed)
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
	Extra            []byte
	OccurredAt       time.Time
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
	price, err := s.replayPrice(ctx, hold, model)
	if err != nil {
		return err
	}
	profile, err := s.Store.RatingProfile(ctx, hold.TenantID)
	if err != nil {
		if isNoRows(err) {
			return ErrPriceUnavailable
		}
		return err
	}
	fx, err := s.replayFX(ctx, hold, price.Currency, profile.SettlementCurrency)
	if err != nil {
		return err
	}
	cacheRead, cacheWrite, reasoning, tools, err := parseExtraMeters(in.Extra)
	if err != nil {
		return err
	}
	occurred := in.OccurredAt
	if occurred.IsZero() {
		occurred = hold.CreatedAt
	}
	loc, err := loadLocation(profile.Timezone)
	if err != nil {
		return ErrPriceUnavailable
	}
	accModel := strings.TrimSpace(hold.Model)
	if accModel == "" {
		accModel = price.PublicModel
	}
	start, end := periodBounds(occurred, profile.BillingCycle, loc)

	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	settled, err := s.Store.LockSettled(ctx, tx, hold.TenantID, accModel, start, end)
	if err != nil {
		return err
	}
	var result ChargeResult
	if unit := normalizeMediaUnit(price.BillUnit); unit != "" {
		media, ok := usage.ParseMedia(in.Extra)
		if !ok || media.Unit != unit {
			return ErrPriceUnavailable
		}
		qty := int64(media.Quantity)
		if qty < 1 {
			return ErrPriceUnavailable
		}
		if !price.HasUnit || !price.UnitPrice.GreaterThan(zero) {
			return ErrPriceUnavailable
		}
		result = mediaCharge(unit, price.UnitPrice, qty, fx.Rate, hold.CostEst)
	} else {
		result, err = ComputeCharge(ChargeInput{
			PromptTokens:     in.PromptTokens,
			CompletionTokens: in.CompletionTokens,
			CacheReadTokens:  cacheRead,
			CacheWriteTokens: cacheWrite,
			ReasoningTokens:  reasoning,
			ToolCallCount:    tools,
			OccurredAt:       occurred,
			Timezone:         profile.Timezone,
		}, s.ratedSnapshot(ctx, price, occurred), fx, settled, hold.CostEst, true)
		if err != nil {
			return err
		}
	}
	detail, err := json.Marshal(RatingDetail{
		Lines:               result.Lines,
		ListAmount:          result.GrossSettlement.StringFixed(8),
		DiscountAmount:      result.DiscountAmount.StringFixed(8),
		ListCurrency:        profile.SettlementCurrency,
		FXRate:              result.FXRate.StringFixed(8),
		RawSettlement:       result.CostReal.Add(result.Gap).StringFixed(8),
		CostReal:            result.CostReal.StringFixed(8),
		Capped:              result.Capped,
		BillableTokens:      result.BillableTokens,
		PeriodSettledBefore: settled,
	})
	if err != nil {
		return err
	}
	if err := s.finishHoldTx(ctx, tx, hold, finishOpts{
		Status:       HoldReleased,
		CostReal:     result.CostReal,
		WriteCharge:  true,
		InTok:        in.PromptTokens,
		OutTok:       in.CompletionTokens,
		PriceVersion: price.Version,
		PricePlanID:  price.ID,
		RatingDetail: detail,
		Capped:       result.Capped,
		RawCost:      result.CostReal.Add(result.Gap),
		Gap:          result.Gap,
	}); err != nil {
		return err
	}
	if result.Gap.GreaterThan(zero) {
		collected := zero
		if _, err := tx.ExecContext(ctx, `SAVEPOINT gap_collect`); err != nil {
			return err
		}
		taken, err := s.collectGapTx(ctx, tx, hold, result.Gap)
		if err != nil {
			if _, rbErr := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT gap_collect`); rbErr != nil {
				return rbErr
			}
			log.Printf("settlement gap left on anomaly request_id=%s: %v", hold.RequestID, err)
		} else {
			collected = taken
		}
		if _, err := tx.ExecContext(ctx, `RELEASE SAVEPOINT gap_collect`); err != nil {
			return err
		}
		unpaid := result.Gap.Sub(collected)
		if unpaid.IsNegative() {
			unpaid = zero
		}
		status := AnomalyPending
		if !unpaid.GreaterThan(zero) {
			status = AnomalySettled
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE billing_anomaly SET gap = ?, status = ? WHERE request_id = ?`,
			unpaid.StringFixed(8), status, hold.RequestID); err != nil {
			return err
		}
	}
	if err := s.Store.AddSettled(ctx, tx, hold.TenantID, accModel, start, result.BillableTokens); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.AddBudgetSpent(ctx, hold.TenantID, hold.TokenID, result.CostReal)
	return nil
}

// collectGapTx books the amount above the freeze when gift, bundle, or remaining
// cash/credit can cover it. Whatever is left stays on billing_anomaly.
func (s *Service) collectGapTx(ctx context.Context, tx *sql.Tx, hold Hold, gap decimal.Decimal) (decimal.Decimal, error) {
	if gap.LessThanOrEqual(zero) {
		return zero, nil
	}
	var status, available, frozen, currency, limit, mode string
	err := tx.QueryRowContext(ctx, `
		SELECT a.status, a.available_credit, a.frozen_credit, a.currency,
		       IFNULL(a.credit_limit, 0), IFNULL(t.billing_mode, 'prepaid')
		FROM accounts a
		JOIN tenant t ON t.id = a.tenant_id
		WHERE a.account_id = ?
		FOR UPDATE`, hold.AccountID).Scan(&status, &available, &frozen, &currency, &limit, &mode)
	if err != nil {
		return zero, err
	}
	if status != AccountActive {
		return zero, nil
	}
	room := dec(available).Sub(dec(frozen)).Add(FreezeCreditRoom(mode, dec(limit)))
	var walletSum string
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(remaining - reserved), 0)
		FROM credit_wallet
		WHERE tenant_id = ? AND kind = ? AND status = ? AND currency = ? AND remaining > reserved AND expire_at > ?
		FOR UPDATE`, hold.TenantID, WalletGift, WalletActive, strings.ToUpper(strings.TrimSpace(currency)), s.now()).Scan(&walletSum); err != nil {
		return zero, err
	}
	take := CollectableAmount(gap, dec(walletSum), room)
	if take.LessThanOrEqual(zero) {
		return zero, nil
	}
	plan, err := s.deduct().Split(ctx, tx, hold.TenantID, take, s.now())
	if err != nil {
		return zero, err
	}
	if plan.Cash.GreaterThan(zero) {
		res, err := tx.ExecContext(ctx, `
			UPDATE accounts
			SET available_credit = available_credit - ?, version = version + 1
			WHERE account_id = ? AND status = ? AND available_credit - frozen_credit + ? >= ?`,
			plan.Cash.StringFixed(8), hold.AccountID, AccountActive, FreezeCreditRoom(mode, dec(limit)).StringFixed(8), plan.Cash.StringFixed(8))
		if err != nil {
			return zero, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return zero, fmt.Errorf("account cannot cover settlement gap for hold %s", hold.HoldID)
		}
	}
	if plan.Total().LessThanOrEqual(zero) {
		return zero, nil
	}
	detail, err := json.Marshal(RatingDetail{
		Lines: []RatingLine{{
			Meter:      "settlement_gap",
			Quantity:   0,
			UnitPrice:  plan.Total().StringFixed(8),
			TierCoef:   "1.00000000",
			TimeCoef:   "1.00000000",
			ListAmount: plan.Total().StringFixed(8),
			Unit:       "amount",
		}},
		ListAmount: plan.Total().StringFixed(8),
		CostReal:   plan.Total().StringFixed(8),
	})
	if err != nil {
		return zero, err
	}
	if err := insertSplitLedgers(ctx, tx, hold.AccountID, hold.TenantID, gapRequestID(hold.RequestID), hold.HoldID, currency, 0, 0, 0, plan, chargeMeta{
		RatingDetail: detail,
	}); err != nil {
		return zero, err
	}
	return plan.Total(), nil
}

// freezeCapAnomaly is the billing_anomaly row written when a settlement is capped
// at the freeze. cost_real on that row is the uncapped amount; gap is what the
// customer was not charged. collected later may shrink the remaining gap.
func freezeCapAnomaly(opt finishOpts, charged, costEst decimal.Decimal) (raw, gap decimal.Decimal, write bool) {
	if !opt.Capped {
		return zero, zero, false
	}
	raw = opt.RawCost
	if raw.IsZero() {
		raw = charged.Add(opt.Gap)
	}
	gap = opt.Gap
	if gap.IsZero() && raw.GreaterThan(costEst) {
		gap = raw.Sub(costEst)
	}
	return raw, gap, true
}

type finishOpts struct {
	Status       string
	CostReal     decimal.Decimal
	WriteCharge  bool
	InTok        int64
	OutTok       int64
	PriceVersion int
	PricePlanID  int64
	RatingDetail []byte
	Capped       bool
	RawCost      decimal.Decimal
	Gap          decimal.Decimal
}

func (s *Service) finishHold(ctx context.Context, hold Hold, opt finishOpts) error {
	tx, err := s.Store.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.finishHoldTx(ctx, tx, hold, opt); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) finishHoldTx(ctx context.Context, tx *sql.Tx, hold Hold, opt finishOpts) error {
	nextStatus := opt.Status
	inTok, outTok := opt.InTok, opt.OutTok
	priceVersion := opt.PriceVersion

	if err := tx.QueryRowContext(ctx, `SELECT account_id FROM accounts WHERE account_id = ? FOR UPDATE`, hold.AccountID).Scan(new(int64)); err != nil {
		return err
	}
	cashFrozen := hold.CostEst.Sub(hold.GiftReserved)
	if cashFrozen.IsNegative() {
		cashFrozen = zero
	}
	cash := decimal.Zero
	plan := DeductPlan{}
	if opt.WriteCharge {
		gift, err := consumeGiftReservation(ctx, tx, hold.HoldID, opt.CostReal)
		if err != nil {
			return err
		}
		plan.Gift = gift
		cash = opt.CostReal.Sub(gift)
		if cash.IsNegative() {
			cash = zero
		}
		plan.Cash = cash
	} else if err := releaseGiftReservation(ctx, tx, hold.HoldID); err != nil {
		return err
	}

	res, err := tx.ExecContext(ctx, `
		UPDATE accounts
		SET available_credit = available_credit - ?,
		    frozen_credit = frozen_credit - ?,
		    version = version + 1
		WHERE account_id = ? AND frozen_credit >= ?`,
		cash.StringFixed(8), cashFrozen.StringFixed(8), hold.AccountID, cashFrozen.StringFixed(8))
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
		if err := insertSplitLedgers(ctx, tx, hold.AccountID, hold.TenantID, hold.RequestID, hold.HoldID, acct.Currency, inTok, outTok, priceVersion, plan, chargeMeta{
			PricePlanID:  opt.PricePlanID,
			RatingDetail: opt.RatingDetail,
		}); err != nil {
			return err
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, price_plan_id, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hold.AccountID, hold.TenantID, hold.RequestID, hold.HoldID, LedgerRelease, cashFrozen.StringFixed(8),
		acct.Currency, inTok, outTok, priceVersion, nullID(opt.PricePlanID), LedgerConfirmed)
	if err != nil && !isDup(err) {
		return err
	}

	if raw, gap, write := freezeCapAnomaly(opt, costReal, hold.CostEst); write {
		_, _ = tx.ExecContext(ctx, `
			INSERT IGNORE INTO billing_anomaly (request_id, hold_id, tenant_id, cost_est, cost_real, gap, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			hold.RequestID, hold.HoldID, hold.TenantID,
			hold.CostEst.StringFixed(8), raw.StringFixed(8), gap.StringFixed(8), AnomalyPending)
	}

	return nil
}

type chargeMeta struct {
	PricePlanID  int64
	RatingDetail []byte
}

func insertSplitLedgers(ctx context.Context, tx *sql.Tx, accountID, tenantID int64, requestID, holdID, currency string, inTok, outTok int64, priceVersion int, plan DeductPlan, meta chargeMeta) error {
	write := func(typ string, amt decimal.Decimal, allowZero bool) error {
		if amt.LessThan(zero) || (amt.IsZero() && !allowZero) {
			return nil
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO ledger (account_id, tenant_id, request_id, hold_id, type, amount, currency, input_tokens, output_tokens, price_version, price_plan_id, rating_detail, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			accountID, tenantID, requestID, nullIfEmpty(holdID), typ, amt.StringFixed(8),
			currency, inTok, outTok, priceVersion, nullID(meta.PricePlanID), nullJSON(meta.RatingDetail), LedgerConfirmed)
		if err != nil && !isDup(err) {
			return err
		}
		return nil
	}
	if err := write(LedgerGiftCharge, plan.Gift, false); err != nil {
		return err
	}
	if err := write(LedgerBundleCharge, plan.Bundle, false); err != nil {
		return err
	}
	if err := write(LedgerCharge, plan.Cash, false); err != nil {
		return err
	}
	if plan.Total().IsZero() {
		return write(LedgerCharge, zero, true)
	}
	return nil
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
		if err := s.chargeResourceUsage(ctx, requestID, fact); err != nil {
			return err
		}
		s.recordUpstreamCost(ctx, fact)
		return nil
	}
	policy, err := s.Store.FailChargePolicy(ctx, hold.TenantID)
	if err != nil && !isNoRows(err) {
		return err
	}
	kind, reason := settleFromUsage(fact, hold, policy)
	billed := fact
	if kind == settleCharge && NormalizeFailChargePolicy(policy) == FailChargeInputOnly && !usageStatusOK(fact.StatusCode) {
		billed = inputOnlyFact(fact)
	}
	var settleErr error
	switch kind {
	case settleRelease:
		_, settleErr = s.Release(ctx, ReleaseReq{RequestID: requestID, Reason: reason})
	case settleCharge:
		settleErr = s.Charge(ctx, ChargeReq{
			RequestID:        requestID,
			TenantID:         hold.TenantID,
			Model:            billed.Model,
			PromptTokens:     billed.PromptTokens,
			CompletionTokens: billed.CompletionTokens,
			Extra:            billed.Extra,
			OccurredAt:       billed.CreatedAt,
		})
	}
	if settleErr != nil {
		return settleErr
	}
	s.recordUpstreamCost(ctx, fact)
	return nil
}

func skipsUpstreamCost(extra []byte) bool {
	if len(bytes.TrimSpace(extra)) == 0 {
		return false
	}
	var wrap struct {
		ResponseCache string `json:"response_cache"`
	}
	if err := json.Unmarshal(extra, &wrap); err != nil {
		return false
	}
	return wrap.ResponseCache == usage.ResponseCacheHit || wrap.ResponseCache == usage.ResponseCacheCoalesce
}

func (s *Service) recordUpstreamCost(ctx context.Context, fact UsageFact) {
	if s == nil || s.Store == nil || fact.ChannelID <= 0 || strings.TrimSpace(fact.RequestID) == "" {
		return
	}
	// A hit or a coalesced replay did not call upstream. Customer charge still uses the tokens.
	if skipsUpstreamCost(fact.Extra) {
		return
	}
	if media, mok := usage.ParseMedia(fact.Extra); mok {
		unitPrice, uok, uerr := s.Store.RouteUnitCost(ctx, fact.TenantID, fact.ChannelID, fact.Model)
		if uerr != nil {
			log.Printf("upstream unit cost request_id=%s: %v", fact.RequestID, uerr)
			return
		}
		if uok {
			qty := int64(media.Quantity)
			amt := unitPrice.Mul(decimal.NewFromInt(qty))
			if qty > 0 && amt.GreaterThan(zero) {
				if err := s.Store.InsertUpstreamCost(ctx, UpstreamCostRow{
					RequestID:  fact.RequestID,
					TenantID:   fact.TenantID,
					ChannelID:  fact.ChannelID,
					Model:      fact.Model,
					OutputTok:  qty,
					Amount:     amt,
					Currency:   DefaultCurrency,
					OccurredAt: fact.CreatedAt,
				}); err != nil {
					log.Printf("upstream cost request_id=%s: %v", fact.RequestID, err)
				}
			}
			return
		}
	}
	inPrice, outPrice, ok, err := s.Store.RouteCostPrices(ctx, fact.TenantID, fact.ChannelID, fact.Model)
	if err != nil {
		log.Printf("upstream cost price request_id=%s: %v", fact.RequestID, err)
		return
	}
	if !ok {
		return
	}
	amt := UpstreamTokenCost(fact.PromptTokens, fact.CompletionTokens, inPrice, outPrice)
	if amt.LessThanOrEqual(zero) {
		return
	}
	if err := s.Store.InsertUpstreamCost(ctx, UpstreamCostRow{
		RequestID:  fact.RequestID,
		TenantID:   fact.TenantID,
		ChannelID:  fact.ChannelID,
		Model:      fact.Model,
		InputTok:   fact.PromptTokens,
		OutputTok:  fact.CompletionTokens,
		Amount:     amt,
		Currency:   DefaultCurrency,
		OccurredAt: fact.CreatedAt,
	}); err != nil {
		log.Printf("upstream cost request_id=%s: %v", fact.RequestID, err)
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
	var mode, resourceType string
	switch err := s.Store.DB.QueryRowContext(ctx, `SELECT billing_mode, IFNULL(resource_type, '') FROM resource_sku WHERE sku_code = ?`, sku).Scan(&mode, &resourceType); {
	case err == nil && mode == "subscription":
		return nil
	case err != nil && !isNoRows(err):
		return err
	}
	kind := strings.TrimSpace(resourceType)
	if kind == "" || kind == "token" {
		kind = "compute"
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
		RequestID:    usageChargeRequestID(kind, requestID),
		SKUCode:      sku,
		Kind:         kind,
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

	if err := tx.QueryRowContext(ctx, `SELECT account_id FROM accounts WHERE account_id = ? FOR UPDATE`, acct.AccountID).Scan(new(int64)); err != nil {
		return err
	}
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
	if plan.Cash.GreaterThan(zero) {
		booked, err := deductCash(ctx, tx, acct.AccountID, plan.Cash, in.Strict)
		if err != nil {
			return err
		}
		plan.Cash = booked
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
	detail, err := json.Marshal(RatingDetail{
		ListAmount:     in.Amount.StringFixed(8),
		DiscountAmount: zero.StringFixed(8),
		ListCurrency:   acct.Currency,
		FXRate:         decimal.NewFromInt(1).StringFixed(8),
		CostReal:       plan.Total().StringFixed(8),
	})
	if err != nil {
		return err
	}
	if err := insertSplitLedgers(ctx, tx, acct.AccountID, in.TenantID, in.RequestID, "", acct.Currency, 0, 0, in.PriceVersion, plan, chargeMeta{RatingDetail: detail}); err != nil {
		return err
	}
	return tx.Commit()
}

type TopUpReq struct {
	TenantID int64
	Amount   decimal.Decimal
	RefNo    string
}

// cashTake is the cash portion that can actually leave available_credit.
// A stale spendable snapshot must not book a CHARGE the account did not pay.
func cashTake(status string, spendable, need decimal.Decimal, strict bool) (decimal.Decimal, error) {
	if need.LessThanOrEqual(zero) {
		return zero, nil
	}
	if spendable.LessThan(zero) {
		spendable = zero
	}
	if status == AccountActive && spendable.GreaterThanOrEqual(need) {
		return need, nil
	}
	if strict {
		return zero, ErrInsufficientBalance
	}
	if status != AccountActive || spendable.LessThanOrEqual(zero) {
		return zero, nil
	}
	return spendable, nil
}

func deductCash(ctx context.Context, tx *sql.Tx, accountID int64, need decimal.Decimal, strict bool) (decimal.Decimal, error) {
	var status, available, frozen string
	if err := tx.QueryRowContext(ctx, `
		SELECT status, available_credit, frozen_credit
		FROM accounts WHERE account_id = ? FOR UPDATE`, accountID).Scan(&status, &available, &frozen); err != nil {
		return zero, err
	}
	take, err := cashTake(status, dec(available).Sub(dec(frozen)), need, strict)
	if err != nil || take.LessThanOrEqual(zero) {
		return take, err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE accounts
		SET available_credit = available_credit - ?, version = version + 1
		WHERE account_id = ? AND status = ? AND available_credit - frozen_credit >= ?`,
		take.StringFixed(8), accountID, AccountActive, take.StringFixed(8))
	if err != nil {
		return zero, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if strict {
			return zero, ErrInsufficientBalance
		}
		return zero, nil
	}
	return take, nil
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
	PublicModel string          `json:"public_model"`
	SKUCode     string          `json:"sku_code"`
	Currency    string          `json:"currency"`
	InputPrice  string          `json:"input_price"`
	OutputPrice string          `json:"output_price"`
	UnitPrice   string          `json:"unit_price"`
	BillUnit    string          `json:"bill_unit"`
	TenantID    int64           `json:"tenant_id"`
	Rules       json.RawMessage `json:"rules"`
}

func (s *Service) CreateDraft(ctx context.Context, in PriceWrite) (PricePlan, error) {
	p, err := parsePriceWrite(in)
	if err != nil {
		return PricePlan{}, err
	}
	if p.TenantID > 0 {
		ok, err := s.Store.TenantExists(ctx, p.TenantID)
		if err != nil {
			return PricePlan{}, err
		}
		if !ok {
			return PricePlan{}, fmt.Errorf("%w: tenant", ErrInvalidModel)
		}
	}
	ver, err := s.Store.NextPriceVersion(ctx, p.PublicModel, p.TenantID)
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

// Publish puts a draft in force from effectiveFrom (zero = now). A non-zero
// effectiveTo closes the window; it must lie after both the start and now.
func (s *Service) Publish(ctx context.Context, id int64, effectiveFrom, effectiveTo time.Time) (PricePlan, error) {
	cur, err := s.Store.GetPrice(ctx, id)
	if err != nil {
		return PricePlan{}, err
	}
	if cur.Status != PriceDraft {
		return PricePlan{}, ErrAlreadyPublished
	}
	if err := ValidateRules(cur.Rules); err != nil {
		return PricePlan{}, err
	}
	if effectiveFrom.IsZero() {
		effectiveFrom = s.now()
	}
	if !effectiveTo.IsZero() {
		if !effectiveTo.After(effectiveFrom) {
			return PricePlan{}, fmt.Errorf("%w：失效时间必须晚于生效时间", ErrInvalidWindow)
		}
		if !effectiveTo.After(s.now()) {
			return PricePlan{}, fmt.Errorf("%w：失效时间已经过去", ErrInvalidWindow)
		}
	}
	if err := s.Store.PublishPrice(ctx, id, effectiveFrom, effectiveTo); err != nil {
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
		TenantID:    in.TenantID,
		Currency:    cur,
		InputPrice:  inPrice,
		OutputPrice: outPrice,
	}
	if in.TenantID < 0 {
		return PricePlan{}, ErrInvalidModel
	}
	rules, err := normalizeRules(in.Rules)
	if err != nil {
		return PricePlan{}, err
	}
	p.Rules = rules
	if strings.TrimSpace(in.UnitPrice) != "" {
		u, err := parseMoney(in.UnitPrice)
		if err != nil {
			return PricePlan{}, err
		}
		p.UnitPrice = u
		p.HasUnit = true
	}
	p.BillUnit = normalizeMediaUnit(in.BillUnit)
	if p.BillUnit != "" && (!p.HasUnit || !p.UnitPrice.GreaterThan(zero)) {
		return PricePlan{}, fmt.Errorf("%w: unit_price", ErrInvalidModel)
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
		if !p.InForce(now) {
			continue
		}
		keys := []string{fmt.Sprintf("m:%s:%d", p.PublicModel, p.TenantID)}
		if sku := strings.TrimSpace(p.SKUCode); sku != "" && p.TenantID == 0 {
			keys = append(keys, "s:"+sku)
		}
		for _, key := range keys {
			prev, ok := best[key]
			if !ok || priceNewer(p, prev) {
				best[key] = p
			}
		}
	}
	seen := map[int64]struct{}{}
	out := make([]PricePlan, 0, len(best))
	for _, p := range best {
		if _, ok := seen[p.ID]; ok {
			continue
		}
		seen[p.ID] = struct{}{}
		out = append(out, p)
	}
	return out, nil
}

func priceNewer(a, b PricePlan) bool {
	if a.EffectiveFrom.After(b.EffectiveFrom) {
		return true
	}
	return a.EffectiveFrom.Equal(b.EffectiveFrom) && a.Version > b.Version
}

func (s *Service) replayPrice(ctx context.Context, hold Hold, model string) (PricePlan, error) {
	if hold.PricePlanID > 0 {
		p, err := s.Store.GetPrice(ctx, hold.PricePlanID)
		if err != nil {
			if isNoRows(err) {
				return PricePlan{}, ErrPriceUnavailable
			}
			return PricePlan{}, err
		}
		return p, nil
	}
	p, err := s.Store.EffectivePrice(ctx, model, hold.TenantID, hold.CreatedAt)
	if err != nil && isNoRows(err) {
		p, err = s.Store.EffectivePrice(ctx, model, hold.TenantID, s.now())
	}
	if err != nil {
		if isNoRows(err) {
			return PricePlan{}, ErrPriceUnavailable
		}
		return PricePlan{}, err
	}
	return p, nil
}

func (s *Service) replayFX(ctx context.Context, hold Hold, listCCY, settleCCY string) (FXSnapshot, error) {
	if hold.ExchangeRateID > 0 {
		row, err := s.Store.GetRate(ctx, hold.ExchangeRateID)
		if err != nil || row.Rate.LessThanOrEqual(zero) {
			return FXSnapshot{}, ErrPriceUnavailable
		}
		return FXSnapshot{ID: row.ID, Rate: row.Rate}, nil
	}
	listCCY = strings.ToUpper(strings.TrimSpace(listCCY))
	settleCCY = strings.ToUpper(strings.TrimSpace(settleCCY))
	if listCCY == "" {
		listCCY = DefaultCurrency
	}
	if settleCCY == "" {
		settleCCY = DefaultCurrency
	}
	if listCCY == settleCCY {
		return FXSnapshot{Rate: decimal.NewFromInt(1)}, nil
	}
	return FXSnapshot{}, ErrPriceUnavailable
}

func (s *Service) resolveFX(ctx context.Context, from, to string, at time.Time) (FXSnapshot, error) {
	from = strings.ToUpper(strings.TrimSpace(from))
	to = strings.ToUpper(strings.TrimSpace(to))
	if from == "" {
		from = DefaultCurrency
	}
	if to == "" {
		to = DefaultCurrency
	}
	if from == to {
		return FXSnapshot{Rate: decimal.NewFromInt(1)}, nil
	}
	row, err := s.Store.LatestRate(ctx, from, to, at)
	if err != nil {
		if isNoRows(err) {
			return FXSnapshot{}, ErrPriceUnavailable
		}
		return FXSnapshot{}, err
	}
	if row.Rate.LessThanOrEqual(zero) {
		return FXSnapshot{}, ErrPriceUnavailable
	}
	return FXSnapshot{ID: row.ID, Rate: row.Rate}, nil
}

type QuoteReq struct {
	PublicModel      string `json:"public_model"`
	TenantID         int64  `json:"tenant_id"`
	PricePlanID      int64  `json:"price_plan_id"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	ReasoningTokens  int64  `json:"reasoning_tokens"`
	ToolCallCount    int64  `json:"tool_call_count"`
	OccurredAt       string `json:"occurred_at"`
	PeriodSettled    int64  `json:"period_settled_tokens"`
}

type QuoteDTO struct {
	CostReal       string       `json:"cost_real"`
	Currency       string       `json:"currency"`
	ListAmount     string       `json:"list_amount"`
	ListCurrency   string       `json:"list_currency"`
	FXRate         string       `json:"fx_rate"`
	Lines          []RatingLine `json:"lines"`
	BillableTokens int64        `json:"billable_tokens"`
	PricePlanID    int64        `json:"price_plan_id"`
	PriceVersion   int          `json:"price_version"`
}

func (s *Service) ratedSnapshot(ctx context.Context, price PricePlan, at time.Time) PriceSnapshot {
	snap := price.Snapshot()
	if price.TenantID <= 0 || s == nil || s.Store == nil {
		return snap
	}
	list, err := s.Store.latestList(ctx, "public_model", price.PublicModel, at)
	if err != nil {
		return snap
	}
	snap.CatalogInput = list.InputPrice
	snap.CatalogOutput = list.OutputPrice
	return snap
}

func (s *Service) Quote(ctx context.Context, in QuoteReq) (QuoteDTO, error) {
	at := s.now()
	if strings.TrimSpace(in.OccurredAt) != "" {
		parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.OccurredAt))
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, strings.TrimSpace(in.OccurredAt))
		}
		if err != nil {
			return QuoteDTO{}, fmt.Errorf("%w: occurred_at", ErrInvalidRules)
		}
		at = parsed
	}
	var price PricePlan
	var err error
	if in.PricePlanID > 0 {
		price, err = s.Store.GetPrice(ctx, in.PricePlanID)
	} else {
		model := strings.TrimSpace(in.PublicModel)
		if model == "" {
			return QuoteDTO{}, ErrInvalidModel
		}
		price, err = s.Store.EffectivePrice(ctx, model, in.TenantID, at)
	}
	if err != nil {
		if isNoRows(err) {
			return QuoteDTO{}, ErrPriceUnavailable
		}
		return QuoteDTO{}, err
	}
	profile := RatingProfile{BillingCycle: "monthly", SettlementCurrency: DefaultCurrency, Timezone: defaultTimezone}
	if in.TenantID > 0 {
		profile, err = s.Store.RatingProfile(ctx, in.TenantID)
		if err != nil {
			if isNoRows(err) {
				return QuoteDTO{}, ErrPriceUnavailable
			}
			return QuoteDTO{}, err
		}
	}
	if in.PeriodSettled < 0 {
		return QuoteDTO{}, fmt.Errorf("%w: period_settled_tokens", ErrInvalidRules)
	}
	fx, err := s.resolveFX(ctx, price.Currency, profile.SettlementCurrency, at)
	if err != nil {
		return QuoteDTO{}, err
	}
	result, err := ComputeCharge(ChargeInput{
		PromptTokens:     in.PromptTokens,
		CompletionTokens: in.CompletionTokens,
		CacheReadTokens:  in.CacheReadTokens,
		CacheWriteTokens: in.CacheWriteTokens,
		ReasoningTokens:  in.ReasoningTokens,
		ToolCallCount:    in.ToolCallCount,
		OccurredAt:       at,
		Timezone:         profile.Timezone,
	}, s.ratedSnapshot(ctx, price, at), fx, in.PeriodSettled, zero, false)
	if err != nil {
		return QuoteDTO{}, err
	}
	return QuoteDTO{
		CostReal:       moneyString(result.CostReal),
		Currency:       profile.SettlementCurrency,
		ListAmount:     moneyString(result.ListAmount),
		ListCurrency:   price.Currency,
		FXRate:         result.FXRate.StringFixed(8),
		Lines:          result.Lines,
		BillableTokens: result.BillableTokens,
		PricePlanID:    price.ID,
		PriceVersion:   price.Version,
	}, nil
}

func (s *Service) ResolvedPrices(ctx context.Context, tenantID int64) ([]PricePlan, error) {
	now := s.now()
	rows, err := s.Store.PublishedCandidates(ctx, tenantID, now)
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	out := make([]PricePlan, 0)
	for _, row := range rows {
		if _, ok := seen[row.PublicModel]; ok {
			continue
		}
		seen[row.PublicModel] = struct{}{}
		picked, ok := SelectPrice(rows, row.PublicModel, tenantID, now)
		if ok {
			out = append(out, picked)
		}
	}
	return out, nil
}

type FXWrite struct {
	FromCCY       string `json:"from_ccy"`
	ToCCY         string `json:"to_ccy"`
	Rate          string `json:"rate"`
	EffectiveFrom string `json:"effective_from"`
	Source        string `json:"source"`
}

func (s *Service) AppendRate(ctx context.Context, in FXWrite) (ExchangeRate, error) {
	from := strings.ToUpper(strings.TrimSpace(in.FromCCY))
	to := strings.ToUpper(strings.TrimSpace(in.ToCCY))
	if len(from) < 3 || len(to) < 3 || from == to {
		return ExchangeRate{}, ErrInvalidFX
	}
	rate, err := parseMoney(in.Rate)
	if err != nil || !rate.GreaterThan(zero) {
		return ExchangeRate{}, ErrInvalidFX
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.EffectiveFrom))
	if err != nil {
		at, err = time.Parse(time.RFC3339, strings.TrimSpace(in.EffectiveFrom))
	}
	if err != nil || at.IsZero() {
		return ExchangeRate{}, fmt.Errorf("%w: effective_from", ErrInvalidFX)
	}
	source := strings.TrimSpace(in.Source)
	if len(source) > 64 {
		source = source[:64]
	}
	id, err := s.Store.InsertRate(ctx, ExchangeRate{
		FromCCY:       from,
		ToCCY:         to,
		Rate:          rate,
		EffectiveFrom: at,
		Source:        source,
	})
	if err != nil {
		if isDup(err) {
			return ExchangeRate{}, fmt.Errorf("%w: duplicate effective_from", ErrInvalidFX)
		}
		return ExchangeRate{}, err
	}
	return s.Store.GetRate(ctx, id)
}

func MapRPCError(err error) (int, string) {
	switch {
	case err == nil:
		return 200, ""
	case errors.Is(err, ErrInsufficientBalance):
		return 402, err.Error()
	case errors.Is(err, ErrBudgetExceeded):
		return 402, err.Error()
	case errors.Is(err, ErrCreditLimitExceeded):
		return 403, err.Error()
	case errors.Is(err, ErrPriceUnavailable):
		return 503, err.Error()
	case errors.Is(err, ErrAccountSuspended):
		return 403, err.Error()
	case errors.Is(err, ErrNotDraft), errors.Is(err, ErrAlreadyPublished), errors.Is(err, ErrNotPublished), errors.Is(err, ErrNotRetired), errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrInvalidModel), errors.Is(err, ErrInvalidRules), errors.Is(err, ErrInvalidFX), errors.Is(err, ErrInvalidWindow):
		return 400, err.Error()
	case errors.Is(err, ErrTestTopupDisabled):
		return 410, err.Error()
	default:
		return 500, err.Error()
	}
}
