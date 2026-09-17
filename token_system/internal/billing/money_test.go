package billing

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func TestComputeChargeCapsAtEstimate(t *testing.T) {
	price := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("2"),
		OutputPrice: decimal.RequireFromString("4"),
		Version:     3,
	}
	est := EstimateCost(1000, 1000, price) // 2 + 4 = 6
	if !est.Equal(decimal.RequireFromString("6")) {
		t.Fatalf("est=%s", est)
	}
	got := ComputeCharge(ChargeInput{PromptTokens: 2000, CompletionTokens: 2000}, price, est)
	if !got.Capped || !got.CostReal.Equal(est) {
		t.Fatalf("%+v", got)
	}
	if !got.Gap.Equal(decimal.RequireFromString("6")) {
		t.Fatalf("gap=%s", got.Gap)
	}
}

func TestComputeChargeUnderEstimate(t *testing.T) {
	price := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("1"),
		OutputPrice: decimal.RequireFromString("2"),
	}
	est := decimal.RequireFromString("10")
	got := ComputeCharge(ChargeInput{PromptTokens: 1000, CompletionTokens: 1000}, price, est)
	if got.Capped || !got.CostReal.Equal(decimal.RequireFromString("3")) {
		t.Fatalf("%+v", got)
	}
}

func TestComputeChargeNoFloat(t *testing.T) {
	price := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("0.002"),
		OutputPrice: decimal.RequireFromString("0.008"),
	}
	got := ComputeCharge(ChargeInput{PromptTokens: 333, CompletionTokens: 667}, price, decimal.RequireFromString("1"))
	if got.CostReal.IsNegative() {
		t.Fatal(got.CostReal)
	}
}

func TestComputeUsageCost(t *testing.T) {
	got := ComputeUsageCost(3600, decimal.RequireFromString("0.0001"))
	if !got.Equal(decimal.RequireFromString("0.36000000")) {
		t.Fatalf("got %s", got)
	}
	if !ComputeUsageCost(0, decimal.RequireFromString("1")).IsZero() {
		t.Fatal("zero seconds")
	}
}

func TestCashOnlyDeductor(t *testing.T) {
	plan := CashOnly{}.Plan(decimal.RequireFromString("1.25"))
	if !plan.Cash.Equal(decimal.RequireFromString("1.25")) {
		t.Fatalf("%+v", plan)
	}
}

func TestParseMoneyRejectsNegative(t *testing.T) {
	if _, err := parseMoney("-1"); err == nil {
		t.Fatal("expected error")
	}
}

func TestTestTopupDisabledByDefault(t *testing.T) {
	svc := NewService(nil)
	if _, err := svc.TestTopup(context.Background(), 1, "10"); err == nil || !errors.Is(err, ErrTestTopupDisabled) {
		t.Fatalf("got %v", err)
	}
}
