package billing

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
)

// 测试替身：计价层在拆桶规则启用时拒绝仍超限的用量；未启用时不因此拒绝。
// 冻结封顶仍把差额留给 billing_anomaly，不向客户多收。
func TestFixtureUsageSplitAndFreezeCap(t *testing.T) {
	fx := FXSnapshot{Rate: decimal.NewFromInt(1)}
	split := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("2"),
		OutputPrice: decimal.RequireFromString("4"),
		Rules:       json.RawMessage(`{"meters":{"cache_read":{"price":"1"},"cache_write":{"price":"1"},"reasoning":{"price":"3"}}}`),
	}
	legacy := PriceSnapshot{InputPrice: split.InputPrice, OutputPrice: split.OutputPrice}

	got, err := ComputeCharge(ChargeInput{
		PromptTokens: 100, CompletionTokens: 10,
		CacheReadTokens: 30, ReasoningTokens: 2,
	}, split, fx, 0, decimal.RequireFromString("1000"), true)
	if err != nil {
		t.Fatal(err)
	}
	if qty := tokenQty(got.Lines); qty != 110 {
		t.Fatalf("split buckets %d, lines %+v", qty, got.Lines)
	}

	_, err = ComputeCharge(ChargeInput{PromptTokens: 10, CompletionTokens: 5, CacheReadTokens: 12}, split, fx, 0, decimal.NewFromInt(1), true)
	if err == nil || !strings.Contains(err.Error(), "usage split") {
		t.Fatalf("cache over limit: %v", err)
	}
	_, err = ComputeCharge(ChargeInput{PromptTokens: 10, CompletionTokens: 5, ReasoningTokens: 9}, split, fx, 0, decimal.NewFromInt(1), true)
	if err == nil || !strings.Contains(err.Error(), "usage split") {
		t.Fatalf("reasoning over limit: %v", err)
	}
	if _, err := ComputeCharge(ChargeInput{PromptTokens: 10, CompletionTokens: 5, CacheReadTokens: 12, ReasoningTokens: 9}, legacy, fx, 0, decimal.NewFromInt(100), true); err != nil {
		t.Fatalf("legacy rules must not reject over-limit cache: %v", err)
	}

	est := EstimateCost(1000, 1000, legacy)
	capped, err := ComputeCharge(ChargeInput{PromptTokens: 2000, CompletionTokens: 2000}, legacy, fx, 0, est, true)
	if err != nil {
		t.Fatal(err)
	}
	raw, gap, write := freezeCapAnomaly(finishOpts{Capped: capped.Capped, CostReal: capped.CostReal, Gap: capped.Gap, RawCost: capped.CostReal.Add(capped.Gap)}, capped.CostReal, est)
	if !write || !gap.Equal(decimal.RequireFromString("6")) || !raw.Equal(est.Add(gap)) || !capped.CostReal.Equal(est) {
		t.Fatalf("anomaly write=%v raw=%s gap=%s charged=%s", write, raw, gap, capped.CostReal)
	}
}

func TestFixtureFailChargeInputOnly(t *testing.T) {
	fact := UsageFact{
		StatusCode:       500,
		PromptTokens:     9,
		CompletionTokens: 4,
		TotalTokens:      13,
		Extra:            []byte(`{"reasoning_tokens":3,"tool_call_count":2}`),
	}
	kind, reason := settleFromUsage(fact, Hold{Status: HoldActive}, FailChargeInputOnly)
	if kind != settleCharge || reason != "upstream_failed_input" {
		t.Fatalf("%v %s", kind, reason)
	}
	billed := inputOnlyFact(fact)
	if billed.PromptTokens != 9 || billed.CompletionTokens != 0 {
		t.Fatalf("%+v", billed)
	}
	var extra map[string]any
	if err := json.Unmarshal(billed.Extra, &extra); err != nil {
		t.Fatal(err)
	}
	if extra["reasoning_tokens"] != float64(0) || extra["tool_call_count"] != float64(0) {
		t.Fatalf("extra %+v", extra)
	}
	waive, _ := settleFromUsage(fact, Hold{Status: HoldActive}, FailChargeWaive)
	if waive != settleRelease {
		t.Fatalf("waive %v", waive)
	}
}

func tokenQty(lines []RatingLine) int64 {
	var n int64
	for _, ln := range lines {
		if ln.Unit == "1k_tokens" {
			n += ln.Quantity
		}
	}
	return n
}
