package billing

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// TokenUnit is how many tokens one input/output price covers.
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

func ComputeUsageCost(gpuSeconds float64, unitPrice decimal.Decimal) decimal.Decimal {
	if gpuSeconds <= 0 || unitPrice.LessThanOrEqual(zero) {
		return zero
	}
	return decimal.NewFromFloat(gpuSeconds).Mul(unitPrice).RoundBank(exp8)
}

// DeductPlan is the reserved deduction-order hook. This phase only uses cash.
type DeductPlan struct {
	Cash decimal.Decimal
}

type Deductor interface {
	Plan(amount decimal.Decimal) DeductPlan
}

type CashOnly struct{}

func (CashOnly) Plan(amount decimal.Decimal) DeductPlan {
	return DeductPlan{Cash: amount}
}
