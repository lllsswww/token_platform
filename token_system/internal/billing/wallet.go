package billing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// errCoverShort means gift balance plus cash spendable cannot cover the estimate.
var errCoverShort = errors.New("cover short")

type WalletTake struct {
	ID     int64
	Kind   string
	Amount decimal.Decimal
}

type CreditWallet struct {
	ID        int64           `json:"id"`
	TenantID  int64           `json:"tenant_id"`
	Kind      string          `json:"kind"`
	BundleID  int64           `json:"bundle_id,omitempty"`
	OrderNo   string          `json:"order_no,omitempty"`
	Remaining decimal.Decimal `json:"-"`
	Currency  string          `json:"currency"`
	ExpireAt  time.Time       `json:"expire_at"`
	Status    string          `json:"status"`
	Version   int64           `json:"version"`
	CreatedAt time.Time       `json:"created_at"`
}

type CreditWalletDTO struct {
	ID        int64  `json:"id"`
	TenantID  int64  `json:"tenant_id"`
	Kind      string `json:"kind"`
	BundleID  int64  `json:"bundle_id,omitempty"`
	OrderNo   string `json:"order_no,omitempty"`
	Remaining string `json:"remaining"`
	Currency  string `json:"currency"`
	ExpireAt  string `json:"expire_at"`
	Status    string `json:"status"`
	Version   int64  `json:"version"`
	CreatedAt string `json:"created_at"`
	CarryOver bool   `json:"carry_over"`
}

func (w CreditWallet) ToDTO() CreditWalletDTO {
	bundleID := w.BundleID
	return CreditWalletDTO{
		ID:        w.ID,
		TenantID:  w.TenantID,
		Kind:      w.Kind,
		BundleID:  bundleID,
		OrderNo:   w.OrderNo,
		Remaining: moneyString(w.Remaining),
		Currency:  w.Currency,
		ExpireAt:  w.ExpireAt.Format(time.RFC3339Nano),
		Status:    w.Status,
		Version:   w.Version,
		CreatedAt: w.CreatedAt.Format(time.RFC3339Nano),
		CarryOver: false,
	}
}

type openWallet struct {
	ID        int64
	Kind      string
	Remaining decimal.Decimal
}

func allocateWallets(amount decimal.Decimal, wallets []openWallet) (takes []WalletTake, cash decimal.Decimal) {
	rest := amount
	if rest.LessThanOrEqual(zero) {
		return nil, zero
	}
	for _, w := range wallets {
		if rest.LessThanOrEqual(zero) {
			break
		}
		take := w.Remaining
		if take.GreaterThan(rest) {
			take = rest
		}
		if take.LessThanOrEqual(zero) {
			continue
		}
		takes = append(takes, WalletTake{ID: w.ID, Kind: w.Kind, Amount: take})
		rest = rest.Sub(take)
	}
	return takes, rest
}

type GiftBundleCash struct{}

func (d GiftBundleCash) Split(ctx context.Context, tx *sql.Tx, tenantID int64, amount decimal.Decimal, now time.Time) (DeductPlan, error) {
	if amount.LessThanOrEqual(zero) {
		return DeductPlan{}, nil
	}
	if tx == nil || tenantID <= 0 {
		return DeductPlan{Cash: amount}, nil
	}
	var currency string
	if err := tx.QueryRowContext(ctx, `SELECT currency FROM accounts WHERE tenant_id = ?`, tenantID).Scan(&currency); err != nil {
		if isNoRows(err) {
			return DeductPlan{Cash: amount}, nil
		}
		return DeductPlan{}, err
	}
	wallets, err := listOpenWallets(ctx, tx, tenantID, currency, now)
	if err != nil {
		return DeductPlan{}, err
	}
	takes, cash := allocateWallets(amount, wallets)
	plan := DeductPlan{Cash: cash, Takes: takes}
	for _, take := range takes {
		res, err := tx.ExecContext(ctx, `
			UPDATE credit_wallet
			SET remaining = remaining - ?, version = version + 1
			WHERE id = ? AND kind = ? AND status = ? AND remaining - reserved >= ? AND expire_at > ?`,
			take.Amount.StringFixed(8), take.ID, WalletGift, WalletActive, take.Amount.StringFixed(8), now)
		if err != nil {
			return DeductPlan{}, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return DeductPlan{}, fmt.Errorf("credit wallet %d concurrent update", take.ID)
		}
		if take.Kind == WalletGift {
			plan.Gift = plan.Gift.Add(take.Amount)
		}
	}
	return plan, nil
}

func listOpenWallets(ctx context.Context, tx *sql.Tx, tenantID int64, currency string, now time.Time) ([]openWallet, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, kind, remaining - reserved
		FROM credit_wallet
		WHERE tenant_id = ? AND kind = ? AND status = ? AND currency = ? AND remaining > reserved AND expire_at > ?
		ORDER BY expire_at ASC, id ASC
		FOR UPDATE`, tenantID, WalletGift, WalletActive, strings.ToUpper(strings.TrimSpace(currency)), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]openWallet, 0)
	for rows.Next() {
		var w openWallet
		var rem string
		if err := rows.Scan(&w.ID, &w.Kind, &rem); err != nil {
			return nil, err
		}
		w.Remaining = dec(rem)
		out = append(out, w)
	}
	return out, rows.Err()
}

type GrantWalletReq struct {
	TenantID  int64
	Kind      string
	BundleID  int64
	OrderNo   string
	Remaining decimal.Decimal
	Currency  string
	ExpireAt  time.Time
}

func (s *Service) GrantWallet(ctx context.Context, in GrantWalletReq) (CreditWallet, error) {
	if in.TenantID <= 0 {
		return CreditWallet{}, fmt.Errorf("tenant_id is required")
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = WalletGift
	}
	if kind != WalletGift {
		return CreditWallet{}, fmt.Errorf("kind must be gift")
	}
	if in.Remaining.LessThanOrEqual(zero) {
		return CreditWallet{}, ErrInvalidAmount
	}
	orderNo := strings.TrimSpace(in.OrderNo)
	if orderNo != "" {
		if existing, err := s.Store.GetWalletByOrder(ctx, orderNo); err == nil {
			if err := sameOrderWallet(existing, in.TenantID, kind); err != nil {
				return CreditWallet{}, err
			}
			return existing, nil
		} else if !isNoRows(err) {
			return CreditWallet{}, err
		}
	}
	if in.ExpireAt.IsZero() || !in.ExpireAt.After(s.now()) {
		return CreditWallet{}, fmt.Errorf("%w: expire_at must be in the future; unused credit does not carry over", ErrInvalidAmount)
	}
	acct, err := s.Store.EnsureAccount(ctx, in.TenantID)
	if err != nil {
		return CreditWallet{}, err
	}
	cur := strings.ToUpper(strings.TrimSpace(in.Currency))
	if cur == "" {
		cur = acct.Currency
	}
	if !strings.EqualFold(cur, acct.Currency) {
		return CreditWallet{}, fmt.Errorf("%w: currency must match the account", ErrInvalidAmount)
	}
	var bundle any
	if in.BundleID > 0 {
		bundle = in.BundleID
	}
	var order any
	if orderNo != "" {
		order = orderNo
	}
	res, err := s.Store.DB.ExecContext(ctx, `
		INSERT INTO credit_wallet (tenant_id, kind, bundle_id, order_no, remaining, currency, expire_at, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.TenantID, kind, bundle, order, in.Remaining.StringFixed(8), cur, in.ExpireAt, WalletActive)
	if err != nil {
		if orderNo != "" && isDup(err) {
			existing, gerr := s.Store.GetWalletByOrder(ctx, orderNo)
			if gerr != nil {
				return CreditWallet{}, gerr
			}
			if err := sameOrderWallet(existing, in.TenantID, kind); err != nil {
				return CreditWallet{}, err
			}
			return existing, nil
		}
		return CreditWallet{}, err
	}
	id, _ := res.LastInsertId()
	return s.Store.GetWallet(ctx, id)
}

func sameOrderWallet(existing CreditWallet, tenantID int64, kind string) error {
	if existing.TenantID != tenantID {
		return fmt.Errorf("order_no already belongs to another tenant")
	}
	if existing.Kind != kind {
		return fmt.Errorf("order_no already used by a %s wallet", existing.Kind)
	}
	return nil
}

func (s *Service) ExpireWallets(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.Store == nil {
		return 0, nil
	}
	res, err := s.Store.DB.ExecContext(ctx, `
		UPDATE credit_wallet
		SET remaining = 0, status = ?, version = version + 1
		WHERE status = ? AND expire_at <= ? AND reserved = 0`,
		WalletExpired, WalletActive, now)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *Store) GetWallet(ctx context.Context, id int64) (CreditWallet, error) {
	return scanWallet(s.DB.QueryRowContext(ctx, walletSelect+` WHERE id = ?`, id))
}

func (s *Store) GetWalletByOrder(ctx context.Context, orderNo string) (CreditWallet, error) {
	return scanWallet(s.DB.QueryRowContext(ctx, walletSelect+` WHERE order_no = ?`, strings.TrimSpace(orderNo)))
}

func (s *Store) ListWallets(ctx context.Context, tenantID int64) ([]CreditWallet, error) {
	q := walletSelect + ` WHERE 1=1`
	args := []any{}
	if tenantID > 0 {
		q += ` AND tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY status ASC, expire_at ASC, id DESC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]CreditWallet, 0)
	for rows.Next() {
		w, err := scanWallet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

const walletSelect = `
	SELECT id, tenant_id, kind, IFNULL(bundle_id, 0), IFNULL(order_no, ''), remaining, currency, expire_at, status, version, created_at
	FROM credit_wallet`

type giftSlot struct {
	ID        int64
	Remaining decimal.Decimal
	Free      decimal.Decimal
}

// reserveForHold locks gift wallets and reserves the gift portion of costEst.
// cashSpendable is available minus frozen, already read under the account lock.
func reserveForHold(ctx context.Context, tx *sql.Tx, holdID string, tenantID int64, currency string, costEst, cashSpendable, room decimal.Decimal, now time.Time) (giftReserved, cashFreeze decimal.Decimal, err error) {
	if costEst.LessThanOrEqual(zero) {
		return zero, zero, nil
	}
	slots, err := lockGiftSlots(ctx, tx, tenantID, currency, now)
	if err != nil {
		return zero, zero, err
	}
	giftFree := zero
	for _, sl := range slots {
		giftFree = giftFree.Add(sl.Free)
	}
	if cashSpendable.IsNegative() {
		cashSpendable = zero
	}
	if room.IsNegative() {
		room = zero
	}
	if giftFree.Add(cashSpendable).Add(room).LessThan(costEst) {
		return zero, zero, errCoverShort
	}
	giftReserved = costEst
	if giftReserved.GreaterThan(giftFree) {
		giftReserved = giftFree
	}
	cashFreeze = costEst.Sub(giftReserved)
	if err := applyGiftReserve(ctx, tx, holdID, slots, giftReserved); err != nil {
		return zero, zero, err
	}
	return giftReserved, cashFreeze, nil
}

func lockGiftSlots(ctx context.Context, tx *sql.Tx, tenantID int64, currency string, now time.Time) ([]giftSlot, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, remaining, remaining - reserved
		FROM credit_wallet
		WHERE tenant_id = ? AND kind = ? AND status = ? AND currency = ? AND expire_at > ? AND remaining > reserved
		ORDER BY expire_at ASC, id ASC
		FOR UPDATE`, tenantID, WalletGift, WalletActive, strings.ToUpper(strings.TrimSpace(currency)), now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]giftSlot, 0)
	for rows.Next() {
		var sl giftSlot
		var rem, free string
		if err := rows.Scan(&sl.ID, &rem, &free); err != nil {
			return nil, err
		}
		sl.Remaining = dec(rem)
		sl.Free = dec(free)
		if sl.Free.GreaterThan(zero) {
			out = append(out, sl)
		}
	}
	return out, rows.Err()
}

func applyGiftReserve(ctx context.Context, tx *sql.Tx, holdID string, slots []giftSlot, amount decimal.Decimal) error {
	rest := amount
	for _, sl := range slots {
		if rest.LessThanOrEqual(zero) {
			break
		}
		take := sl.Free
		if take.GreaterThan(rest) {
			take = rest
		}
		if take.LessThanOrEqual(zero) {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE credit_wallet
			SET reserved = reserved + ?, version = version + 1
			WHERE id = ? AND kind = ? AND status = ? AND remaining - reserved >= ?`,
			take.StringFixed(8), sl.ID, WalletGift, WalletActive, take.StringFixed(8))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return fmt.Errorf("credit wallet %d concurrent reserve", sl.ID)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO credit_reservation (hold_id, wallet_id, amount) VALUES (?, ?, ?)`,
			holdID, sl.ID, take.StringFixed(8)); err != nil {
			return err
		}
		rest = rest.Sub(take)
	}
	if rest.GreaterThan(zero) {
		return fmt.Errorf("gift reserve short by %s", rest.StringFixed(8))
	}
	return nil
}

// consumeGiftReservation spends up to need from this hold's reservation and releases the rest.
func consumeGiftReservation(ctx context.Context, tx *sql.Tx, holdID string, need decimal.Decimal) (decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT r.wallet_id, r.amount, w.remaining
		FROM credit_reservation r
		JOIN credit_wallet w ON w.id = r.wallet_id
		WHERE r.hold_id = ?
		ORDER BY w.expire_at ASC, w.id ASC
		FOR UPDATE`, holdID)
	if err != nil {
		return zero, err
	}
	defer rows.Close()
	type row struct {
		id, amount, remaining decimal.Decimal
		walletID              int64
	}
	held := make([]row, 0)
	for rows.Next() {
		var r row
		var amt, rem string
		if err := rows.Scan(&r.walletID, &amt, &rem); err != nil {
			return zero, err
		}
		r.amount = dec(amt)
		r.remaining = dec(rem)
		held = append(held, r)
	}
	if err := rows.Err(); err != nil {
		return zero, err
	}
	left := need
	if left.IsNegative() {
		left = zero
	}
	spent := zero
	for _, r := range held {
		take := r.amount
		if take.GreaterThan(left) {
			take = left
		}
		if take.GreaterThan(r.remaining) {
			take = r.remaining
		}
		if take.IsNegative() {
			take = zero
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE credit_wallet
			SET remaining = remaining - ?, reserved = reserved - ?, version = version + 1
			WHERE id = ? AND remaining >= ? AND reserved >= ?`,
			take.StringFixed(8), r.amount.StringFixed(8), r.walletID, take.StringFixed(8), r.amount.StringFixed(8))
		if err != nil {
			return zero, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return zero, fmt.Errorf("credit wallet %d reservation mismatch", r.walletID)
		}
		spent = spent.Add(take)
		left = left.Sub(take)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM credit_reservation WHERE hold_id = ?`, holdID); err != nil {
		return zero, err
	}
	return spent, nil
}

func releaseGiftReservation(ctx context.Context, tx *sql.Tx, holdID string) error {
	_, err := consumeGiftReservation(ctx, tx, holdID, zero)
	return err
}

func scanWallet(row interface{ Scan(dest ...any) error }) (CreditWallet, error) {
	var w CreditWallet
	var rem string
	if err := row.Scan(&w.ID, &w.TenantID, &w.Kind, &w.BundleID, &w.OrderNo, &rem, &w.Currency, &w.ExpireAt, &w.Status, &w.Version, &w.CreatedAt); err != nil {
		return CreditWallet{}, err
	}
	w.Remaining = dec(rem)
	return w, nil
}
