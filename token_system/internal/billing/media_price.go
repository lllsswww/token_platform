package billing

import (
	"strings"

	"github.com/shopspring/decimal"
)

func normalizeMediaUnit(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "image", "video_second", "chars_10k":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func mediaAmount(unitPrice decimal.Decimal, qty int64, fx decimal.Decimal) decimal.Decimal {
	if qty < 1 {
		qty = 1
	}
	amt := unitPrice.Mul(decimal.NewFromInt(qty))
	if fx.GreaterThan(zero) {
		amt = amt.Mul(fx)
	}
	return amt
}

func mediaCharge(unit string, unitPrice decimal.Decimal, qty int64, fx decimal.Decimal, costEst decimal.Decimal) ChargeResult {
	raw := mediaAmount(unitPrice, qty, fx)
	cost := raw
	gap := zero
	capped := false
	if costEst.GreaterThan(zero) && raw.GreaterThan(costEst) {
		gap = raw.Sub(costEst)
		cost = costEst
		capped = true
	}
	return ChargeResult{
		CostReal:        cost,
		ListAmount:      raw,
		GrossSettlement: raw,
		Capped:          capped,
		Gap:             gap,
		FXRate:          fx,
		Lines: []RatingLine{{
			Meter:      unit,
			Quantity:   qty,
			UnitPrice:  unitPrice.StringFixed(8),
			TierCoef:   "1.00000000",
			TimeCoef:   "1.00000000",
			ListAmount: raw.StringFixed(8),
			Unit:       unit,
		}},
	}
}
