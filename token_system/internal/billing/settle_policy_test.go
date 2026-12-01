package billing

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
)

func TestSettleFromUsageFailedEventReleasesByDefault(t *testing.T) {
	kind, reason := settleFromUsage(UsageFact{StatusCode: 504, PromptTokens: 3, TotalTokens: 3}, Hold{Status: HoldActive}, FailChargeWaive)
	if kind != settleRelease || reason != "upstream_failed" {
		t.Fatalf("kind=%d reason=%s", kind, reason)
	}
	kind, _ = settleFromUsage(UsageFact{StatusCode: 502, TotalTokens: 9}, Hold{Status: HoldReleased}, "")
	if kind != settleSkip {
		t.Fatalf("already released hold must skip, kind=%d", kind)
	}
}

func TestSettleFromUsageInputOnlyChargesPrompt(t *testing.T) {
	fact := UsageFact{StatusCode: 504, PromptTokens: 8, CompletionTokens: 5, TotalTokens: 13}
	kind, reason := settleFromUsage(fact, Hold{Status: HoldActive}, FailChargeInputOnly)
	if kind != settleCharge || reason != "upstream_failed_input" {
		t.Fatalf("kind=%d reason=%s", kind, reason)
	}
	billed := inputOnlyFact(fact)
	if billed.PromptTokens != 8 || billed.CompletionTokens != 0 || billed.TotalTokens != 8 {
		t.Fatalf("billed=%+v", billed)
	}
	kind, reason = settleFromUsage(UsageFact{StatusCode: 500}, Hold{Status: HoldActive}, "input-only")
	if kind != settleRelease || reason != "upstream_failed" {
		t.Fatalf("zero prompt must waive, kind=%d reason=%s", kind, reason)
	}
}

func TestSettleFromUsageDisconnectWithTokensCharges(t *testing.T) {
	kind, _ := settleFromUsage(UsageFact{
		StatusCode:       200,
		UsageIncomplete:  true,
		PromptTokens:     4,
		CompletionTokens: 6,
		TotalTokens:      10,
	}, Hold{Status: HoldActive}, FailChargeWaive)
	if kind != settleCharge {
		t.Fatalf("200 disconnect with tokens must Charge, kind=%d", kind)
	}
}

func TestSettleFromUsageIncompleteZeroTokensReleases(t *testing.T) {
	kind, reason := settleFromUsage(UsageFact{StatusCode: 200, UsageIncomplete: true}, Hold{Status: HoldActive}, FailChargeInputOnly)
	if kind != settleRelease || reason != "usage_incomplete" {
		t.Fatalf("kind=%d reason=%s", kind, reason)
	}
}

func TestInputOnlyStripsOutputMeters(t *testing.T) {
	raw := []byte(`{"cache_read_tokens":3,"reasoning_tokens":9,"tool_call_count":2}`)
	got := inputOnlyFact(UsageFact{PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10, Extra: raw})
	read, _, reasoning, tools, err := parseExtraMeters(got.Extra)
	if err != nil {
		t.Fatal(err)
	}
	if read != 3 || reasoning != 0 || tools != 0 {
		t.Fatalf("read=%d reasoning=%d tools=%d", read, reasoning, tools)
	}
}

func TestCollectableAmountUsesWalletThenRoom(t *testing.T) {
	gap := decimal.RequireFromString("10")
	if !CollectableAmount(gap, decimal.RequireFromString("4"), decimal.RequireFromString("3")).Equal(decimal.RequireFromString("7")) {
		t.Fatal("partial cover")
	}
	if !CollectableAmount(gap, decimal.RequireFromString("12"), decimal.Zero).Equal(gap) {
		t.Fatal("wallet covers gap")
	}
	if !CollectableAmount(gap, decimal.Zero, decimal.Zero).IsZero() {
		t.Fatal("nothing to collect")
	}
}

func TestResponseCacheSkipsUpstreamCost(t *testing.T) {
	if !skipsUpstreamCost([]byte(`{"response_cache":"hit"}`)) || !skipsUpstreamCost([]byte(`{"response_cache":"coalesce"}`)) {
		t.Fatal("hit and coalesce must skip upstream cost")
	}
	if skipsUpstreamCost(nil) || skipsUpstreamCost([]byte(`{}`)) || skipsUpstreamCost([]byte(`{"response_cache":"miss"}`)) {
		t.Fatal("only hit and coalesce skip")
	}
	// A nil DB would panic if the cost row were inserted.
	s := &Service{Store: &Store{}}
	s.recordUpstreamCost(context.Background(), UsageFact{
		RequestID: "r-hit", ChannelID: 3, TenantID: 1, Model: "m",
		PromptTokens: 10, CompletionTokens: 2,
		Extra: []byte(`{"response_cache":"hit","cache_read_tokens":1}`),
	})
	s.recordUpstreamCost(context.Background(), UsageFact{
		RequestID: "r-coalesce", ChannelID: 3, TenantID: 1, Model: "m",
		PromptTokens: 10, CompletionTokens: 2,
		Extra: []byte(`{"response_cache":"coalesce"}`),
	})
}

func TestUpstreamTokenCostPerThousand(t *testing.T) {
	got := UpstreamTokenCost(2000, 1000, decimal.RequireFromString("0.002"), decimal.RequireFromString("0.008"))
	if !got.Equal(decimal.RequireFromString("0.01200000")) {
		t.Fatalf("got %s", got)
	}
	if !UpstreamTokenCost(0, 0, decimal.RequireFromString("1"), decimal.RequireFromString("1")).IsZero() {
		t.Fatal("zero tokens")
	}
}

func TestGapRequestIDFitsLedger(t *testing.T) {
	if gapRequestID("req-1") != "gap:req-1" {
		t.Fatal(gapRequestID("req-1"))
	}
	long := gapRequestID(string(make([]byte, 80)))
	if len(long) > 64 || len(long) < 8 {
		t.Fatalf("len=%d id=%s", len(long), long)
	}
}
