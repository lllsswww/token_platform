package billing

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func fx1() FXSnapshot { return FXSnapshot{Rate: decimal.NewFromInt(1)} }

func mustCharge(t *testing.T, usage ChargeInput, price PriceSnapshot, settled int64) ChargeResult {
	t.Helper()
	got, err := ComputeCharge(usage, price, fx1(), settled, decimal.RequireFromString("1000000"), false)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPeakAndOffPeakDiffer(t *testing.T) {
	rules := json.RawMessage(`{"time_windows":[{"days":"1-5","start":"08:00","end":"22:00","coef":"1.2"}]}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), OutputPrice: decimal.RequireFromString("1"), Rules: rules}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	peak := time.Date(2026, 9, 28, 10, 0, 0, 0, loc) // Monday
	off := time.Date(2026, 9, 28, 22, 0, 0, 0, loc)  // end exclusive
	usage := ChargeInput{PromptTokens: 1000, Timezone: "Asia/Shanghai"}
	usage.OccurredAt = peak
	a := mustCharge(t, usage, price, 0)
	usage.OccurredAt = off
	b := mustCharge(t, usage, price, 0)
	if !a.CostReal.Equal(decimal.RequireFromString("1.2")) {
		t.Fatalf("peak=%s", a.CostReal)
	}
	if !b.CostReal.Equal(decimal.RequireFromString("1")) {
		t.Fatalf("off=%s", b.CostReal)
	}
}

func TestProgressiveTierSplits(t *testing.T) {
	rules := json.RawMessage(`{"tiers":[{"upto_tokens":500,"coef":"1"},{"upto_tokens":null,"coef":"0.5"}]}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), OutputPrice: decimal.Zero, Rules: rules}
	got := mustCharge(t, ChargeInput{PromptTokens: 1000}, price, 0)
	if len(got.Lines) != 2 {
		t.Fatalf("lines=%d", len(got.Lines))
	}
	if !got.CostReal.Equal(decimal.RequireFromString("0.75")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
	if got.Lines[0].Quantity != 500 || got.Lines[1].Quantity != 500 {
		t.Fatalf("%+v", got.Lines)
	}
}

func TestTierContinuesAcrossMeters(t *testing.T) {
	rules := json.RawMessage(`{"tiers":[{"upto_tokens":100,"coef":"1"},{"upto_tokens":null,"coef":"0.5"}]}`)
	price := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("1"),
		OutputPrice: decimal.RequireFromString("1"),
		Rules:       rules,
	}
	got := mustCharge(t, ChargeInput{PromptTokens: 80, CompletionTokens: 40}, price, 0)
	if len(got.Lines) != 3 {
		t.Fatalf("lines=%+v", got.Lines)
	}
	if got.Lines[0].Meter != "input" || got.Lines[1].Meter != "output" || got.Lines[2].Meter != "output" {
		t.Fatalf("%+v", got.Lines)
	}
	if got.Lines[1].Quantity != 20 || got.Lines[2].Quantity != 20 {
		t.Fatalf("%+v", got.Lines)
	}
}

func TestCacheSplitUsesOwnPrice(t *testing.T) {
	rules := json.RawMessage(`{"meters":{"cache_read":{"price":"0.1"}}}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), OutputPrice: decimal.RequireFromString("2"), Rules: rules}
	got := mustCharge(t, ChargeInput{PromptTokens: 1000, CacheReadTokens: 400, CompletionTokens: 0}, price, 0)
	if !got.CostReal.Equal(decimal.RequireFromString("0.64")) {
		t.Fatalf("cost=%s lines=%+v", got.CostReal, got.Lines)
	}
}

func TestOmittedCacheUsesInputPriceButStillSplits(t *testing.T) {
	rules := json.RawMessage(`{"time_windows":[{"days":"1-7","start":"00:00","end":"23:59","coef":"1"}]}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), Rules: rules}
	at := time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)
	got := mustCharge(t, ChargeInput{PromptTokens: 1000, CacheReadTokens: 400, OccurredAt: at, Timezone: "UTC"}, price, 0)
	if len(got.Lines) != 2 {
		t.Fatalf("lines=%+v", got.Lines)
	}
	if !got.CostReal.Equal(decimal.RequireFromString("1")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
}

func TestExplicitZeroCacheIsFree(t *testing.T) {
	rules := json.RawMessage(`{"meters":{"cache_read":{"price":"0"}}}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), Rules: rules}
	got := mustCharge(t, ChargeInput{PromptTokens: 1000, CacheReadTokens: 400}, price, 0)
	if !got.CostReal.Equal(decimal.RequireFromString("0.6")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
}

func TestEmptyRulesIgnoreCache(t *testing.T) {
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), OutputPrice: decimal.RequireFromString("2")}
	got := mustCharge(t, ChargeInput{PromptTokens: 1000, CacheReadTokens: 400, CompletionTokens: 1000}, price, 0)
	if len(got.Lines) != 2 {
		t.Fatalf("lines=%+v", got.Lines)
	}
	if !got.CostReal.Equal(decimal.RequireFromString("3")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
}

func TestBrokenSplitIsUnavailable(t *testing.T) {
	rules := json.RawMessage(`{"meters":{"cache_read":{"price":"0.1"}}}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), Rules: rules}
	_, err := ComputeCharge(ChargeInput{PromptTokens: 10, CacheReadTokens: 11}, price, fx1(), 0, zero, false)
	if !errors.Is(err, ErrPriceUnavailable) {
		t.Fatal(err)
	}
	_, err = ComputeCharge(ChargeInput{CompletionTokens: 4, ReasoningTokens: 5, PromptTokens: 1}, price, fx1(), 0, zero, false)
	if !errors.Is(err, ErrPriceUnavailable) {
		t.Fatal(err)
	}
}

func TestMissingFXRejected(t *testing.T) {
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1")}
	_, err := ComputeCharge(ChargeInput{PromptTokens: 1000}, price, FXSnapshot{}, 0, zero, false)
	if !errors.Is(err, ErrPriceUnavailable) {
		t.Fatal(err)
	}
}

func TestTierCoefBecomesSettlementDiscount(t *testing.T) {
	rules := json.RawMessage(`{"tiers":[{"upto_tokens":null,"coef":"0.5"}]}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("2"), Rules: rules}
	got, err := ComputeCharge(ChargeInput{PromptTokens: 1000}, price, fx1(), 0, zero, false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CostReal.Equal(decimal.RequireFromString("1")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
	if !got.GrossSettlement.Equal(decimal.RequireFromString("2")) || !got.DiscountAmount.Equal(decimal.RequireFromString("1")) {
		t.Fatalf("gross=%s discount=%s", got.GrossSettlement, got.DiscountAmount)
	}
}

func TestFXRoundsOnceAfterLines(t *testing.T) {
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1")}
	got, err := ComputeCharge(ChargeInput{PromptTokens: 1000}, price, FXSnapshot{Rate: decimal.RequireFromString("1.1")}, 0, zero, false)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ListAmount.Equal(decimal.RequireFromString("1")) || !got.CostReal.Equal(decimal.RequireFromString("1.1")) {
		t.Fatalf("list=%s settle=%s", got.ListAmount, got.CostReal)
	}
}

func TestToolCallSkipsTier(t *testing.T) {
	rules := json.RawMessage(`{
		"tiers":[{"upto_tokens":10,"coef":"1"},{"upto_tokens":null,"coef":"0.5"}],
		"meters":{"tool_call":{"price":"0.001","unit":"count"}}
	}`)
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), Rules: rules}
	got := mustCharge(t, ChargeInput{PromptTokens: 0, ToolCallCount: 2}, price, 100)
	if len(got.Lines) != 1 || got.Lines[0].Meter != "tool_call" {
		t.Fatalf("%+v", got.Lines)
	}
	if !got.CostReal.Equal(decimal.RequireFromString("0.002")) {
		t.Fatalf("cost=%s", got.CostReal)
	}
	if got.BillableTokens != 0 {
		t.Fatal(got.BillableTokens)
	}
}

func TestCorruptRulesUnavailable(t *testing.T) {
	price := PriceSnapshot{InputPrice: decimal.RequireFromString("1"), Rules: json.RawMessage(`{"nope":1}`)}
	_, err := ComputeCharge(ChargeInput{PromptTokens: 1}, price, fx1(), 0, zero, false)
	if !errors.Is(err, ErrPriceUnavailable) {
		t.Fatal(err)
	}
}

func TestPublishRejectsOverlapAndOpenTier(t *testing.T) {
	err := ValidateRules(json.RawMessage(`{"time_windows":[
		{"days":"1-5","start":"08:00","end":"12:00","coef":"1.2"},
		{"days":"1-5","start":"11:00","end":"18:00","coef":"1.1"}
	]}`))
	if !errors.Is(err, ErrInvalidRules) {
		t.Fatal(err)
	}
	err = ValidateRules(json.RawMessage(`{"tiers":[{"upto_tokens":100,"coef":"1"}]}`))
	if !errors.Is(err, ErrInvalidRules) {
		t.Fatal(err)
	}
	err = ValidateRules(json.RawMessage(`{"time_windows":[{"days":"1-5","start":"22:00","end":"06:00","coef":"0.8"}]}`))
	if !errors.Is(err, ErrInvalidRules) {
		t.Fatal(err)
	}
	if err := ValidateRules(nil); err != nil {
		t.Fatal(err)
	}
}

func TestSelectPricePrefersContract(t *testing.T) {
	at := time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)
	list := PricePlan{PublicModel: "m", Version: 9, Status: PricePublished, HasEffective: true, EffectiveFrom: at, InputPrice: decimal.RequireFromString("9")}
	older := PricePlan{PublicModel: "m", TenantID: 7, Version: 1, Status: PricePublished, HasEffective: true, EffectiveFrom: at.Add(-time.Hour), InputPrice: decimal.RequireFromString("1")}
	got, ok := SelectPrice([]PricePlan{list, older}, "m", 7, at)
	if !ok || got.TenantID != 7 || got.Version != 1 {
		t.Fatalf("%+v ok=%v", got, ok)
	}
	other, ok := SelectPrice([]PricePlan{list, older}, "m", 8, at)
	if !ok || other.TenantID != 0 || other.Version != 9 {
		t.Fatalf("%+v", other)
	}
	future := PricePlan{PublicModel: "m", TenantID: 7, Version: 3, Status: PricePublished, HasEffective: true, EffectiveFrom: at.Add(time.Hour)}
	got, ok = SelectPrice([]PricePlan{list, future}, "m", 7, at)
	if !ok || got.Version != 9 {
		t.Fatalf("future contract must not win: %+v", got)
	}
}

func TestSameEffectiveTimeTakesHigherVersion(t *testing.T) {
	at := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	a := PricePlan{PublicModel: "m", Version: 2, Status: PricePublished, HasEffective: true, EffectiveFrom: at}
	b := PricePlan{PublicModel: "m", Version: 4, Status: PricePublished, HasEffective: true, EffectiveFrom: at}
	got, ok := SelectPrice([]PricePlan{a, b}, "m", 0, at)
	if !ok || got.Version != 4 {
		t.Fatalf("%+v", got)
	}
}
