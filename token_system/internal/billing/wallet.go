package billing

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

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
	wallets, err := listOpenWallets(ctx, tx, tenantID, now)
	if err != nil {
		return DeductPlan{}, err
	}
	takes, cash := allocateWallets(amount, wallets)
	plan := DeductPlan{Cash: cash, Takes: takes}
	for _, take := range takes {
		res, err := tx.ExecContext(ctx, `
			UPDATE credit_wallet
			SET remaining = remaining - ?, version = version + 1
			WHERE id = ? AND status = ? AND remaining >= ?`,
			take.Amount.StringFixed(8), take.ID, WalletActive, take.Amount.StringFixed(8))
		if err != nil {
			return DeductPlan{}, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return DeductPlan{}, fmt.Errorf("credit wallet %d concurrent update", take.ID)
		}
		if take.Kind == WalletGift {
			plan.Gift = plan.Gift.Add(take.Amount)
		} else {
			plan.Bundle = plan.Bundle.Add(take.Amount)
		}
	}
	return plan, nil
}

func listOpenWallets(ctx context.Context, tx *sql.Tx, tenantID int64, now time.Time) ([]openWallet, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, kind, remaining
		FROM credit_wallet
		WHERE tenant_id = ? AND status = ? AND remaining > 0 AND expire_at > ?
		ORDER BY CASE kind WHEN 'gift' THEN 0 WHEN 'bundle' THEN 1 ELSE 2 END,
		         expire_at ASC, id ASC
		FOR UPDATE`, tenantID, WalletActive, now)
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
	if kind != WalletGift && kind != WalletBundle {
		return CreditWallet{}, fmt.Errorf("kind must be gift or bundle")
	}
	if in.Remaining.LessThanOrEqual(zero) {
		return CreditWallet{}, ErrInvalidAmount
	}
	if in.ExpireAt.IsZero() {
		return CreditWallet{}, fmt.Errorf("expire_at is required; unused credit does not carry over")
	}
	cur := strings.ToUpper(strings.TrimSpace(in.Currency))
	if cur == "" {
		cur = DefaultCurrency
	}
	if _, err := s.Store.EnsureAccount(ctx, in.TenantID); err != nil {
		return CreditWallet{}, err
	}
	var bundle any
	if in.BundleID > 0 {
		bundle = in.BundleID
	}
	res, err := s.Store.DB.ExecContext(ctx, `
		INSERT INTO credit_wallet (tenant_id, kind, bundle_id, remaining, currency, expire_at, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		in.TenantID, kind, bundle, in.Remaining.StringFixed(8), cur, in.ExpireAt, WalletActive)
	if err != nil {
		return CreditWallet{}, err
	}
	id, _ := res.LastInsertId()
	return s.Store.GetWallet(ctx, id)
}

func (s *Service) ExpireWallets(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.Store == nil {
		return 0, nil
	}
	res, err := s.Store.DB.ExecContext(ctx, `
		UPDATE credit_wallet
		SET remaining = 0, status = ?, version = version + 1
		WHERE status = ? AND expire_at <= ?`,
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
	SELECT id, tenant_id, kind, IFNULL(bundle_id, 0), remaining, currency, expire_at, status, version, created_at
	FROM credit_wallet`

func scanWallet(row interface{ Scan(dest ...any) error }) (CreditWallet, error) {
	var w CreditWallet
	var rem string
	if err := row.Scan(&w.ID, &w.TenantID, &w.Kind, &w.BundleID, &rem, &w.Currency, &w.ExpireAt, &w.Status, &w.Version, &w.CreatedAt); err != nil {
		return CreditWallet{}, err
	}
	w.Remaining = dec(rem)
	return w, nil
}
