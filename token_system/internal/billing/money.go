package billing

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// TokenUnit is how many tokens one stored input/output price covers (元 / 1K tokens).
// Selling UI lists 元 / 百万 tokens (= stored × 1000); do not change this constant
// without migrating published price_plan rows, or ledger amounts will jump 1000×.
const TokenUnit int64 = 1000

var (
	zero = decimal.Zero
	exp8 = int32(8)
)

func dec(s string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return zero
	}
	return d
}

func moneyString(d decimal.Decimal) string {
	return d.RoundBank(exp8).StringFixed(8)
}

func ParseMoney(s string) (decimal.Decimal, error) {
	return parseMoney(s)
}

func MoneyString(d decimal.Decimal) string {
	return moneyString(d)
}

func parseMoney(s string) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return zero, nil
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return zero, fmt.Errorf("invalid amount %q", s)
	}
	if d.IsNegative() {
		return zero, fmt.Errorf("amount must be >= 0")
	}
	return d.RoundBank(exp8), nil
}

func tokensCost(tokens int64, pricePerK decimal.Decimal) decimal.Decimal {
	if tokens <= 0 || pricePerK.IsZero() {
		return zero
	}
	return decimal.NewFromInt(tokens).Mul(pricePerK).Div(decimal.NewFromInt(TokenUnit)).RoundBank(exp8)
}

// PriceSnapshot is the published version used for both Freeze and Charge.
type PriceSnapshot struct {
	PublicModel string
	Currency    string
	InputPrice  decimal.Decimal
	OutputPrice decimal.Decimal
	Version     int
}

// ChargeInput is the usage side of the pure Charge function.
type ChargeInput struct {
	PromptTokens     int64
	CompletionTokens int64
}

// ChargeResult is separated from DB writes so later rules only change this function.
type ChargeResult struct {
	CostReal decimal.Decimal
	Capped   bool
	Gap      decimal.Decimal
}

// ComputeCharge is a pure function: usage × published price, then cap at cost_est.
func ComputeCharge(usage ChargeInput, price PriceSnapshot, costEst decimal.Decimal) ChargeResult {
	raw := tokensCost(usage.PromptTokens, price.InputPrice).
		Add(tokensCost(usage.CompletionTokens, price.OutputPrice))
	if raw.LessThanOrEqual(costEst) || costEst.IsZero() && raw.IsZero() {
		return ChargeResult{CostReal: raw}
	}
	if costEst.IsZero() && raw.GreaterThan(zero) {
		return ChargeResult{CostReal: zero, Capped: true, Gap: raw}
	}
	if raw.GreaterThan(costEst) {
		return ChargeResult{CostReal: costEst, Capped: true, Gap: raw.Sub(costEst)}
	}
	return ChargeResult{CostReal: raw}
}

func EstimateCost(prompt, completion int64, price PriceSnapshot) decimal.Decimal {
	return tokensCost(prompt, price.InputPrice).Add(tokensCost(completion, price.OutputPrice))
}

func usageChargeRequestID(kind, requestID string) string {
	requestID = strings.TrimSpace(requestID)
	kind = strings.TrimSpace(kind)
	if kind == "" {
		kind = "compute"
	}
	for _, prefix := range []string{"compute:", "storage:", "network:", "token:"} {
		if strings.HasPrefix(requestID, prefix) {
			return fitLedgerID(requestID)
		}
	}
	return fitLedgerID(kind + ":" + requestID)
}

func fitLedgerID(id string) string {
	if len(id) <= 64 {
		return id
	}
	return id[:64]
}

func ComputeUsageCost(qty float64, unitPrice decimal.Decimal) decimal.Decimal {
	if qty <= 0 || unitPrice.LessThanOrEqual(zero) {
		return zero
	}
	return decimal.NewFromFloat(qty).Mul(unitPrice).RoundBank(exp8)
}

// DeductPlan splits a payable amount across gift, bundle, then cash.
type DeductPlan struct {
	Gift   decimal.Decimal
	Bundle decimal.Decimal
	Cash   decimal.Decimal
	Takes  []WalletTake
}

func (p DeductPlan) Total() decimal.Decimal {
	return p.Gift.Add(p.Bundle).Add(p.Cash)
}

type Deductor interface {
	Split(ctx context.Context, tx *sql.Tx, tenantID int64, amount decimal.Decimal, now time.Time) (DeductPlan, error)
}

type CashOnly struct{}

func (CashOnly) Split(_ context.Context, _ *sql.Tx, _ int64, amount decimal.Decimal, _ time.Time) (DeductPlan, error) {
	return DeductPlan{Cash: amount}, nil
}

func (CashOnly) Plan(amount decimal.Decimal) DeductPlan {
	return DeductPlan{Cash: amount}
}
