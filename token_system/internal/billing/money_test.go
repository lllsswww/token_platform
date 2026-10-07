package billing

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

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
	got, err := ComputeCharge(ChargeInput{PromptTokens: 2000, CompletionTokens: 2000}, price, FXSnapshot{Rate: decimal.NewFromInt(1)}, 0, est, true)
	if err != nil {
		t.Fatal(err)
	}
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
	got, err := ComputeCharge(ChargeInput{PromptTokens: 1000, CompletionTokens: 1000}, price, FXSnapshot{Rate: decimal.NewFromInt(1)}, 0, est, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Capped || !got.CostReal.Equal(decimal.RequireFromString("3")) {
		t.Fatalf("%+v", got)
	}
}

func TestComputeChargeNoFloat(t *testing.T) {
	price := PriceSnapshot{
		InputPrice:  decimal.RequireFromString("0.002"),
		OutputPrice: decimal.RequireFromString("0.008"),
	}
	got, err := ComputeCharge(ChargeInput{PromptTokens: 333, CompletionTokens: 667}, price, FXSnapshot{Rate: decimal.NewFromInt(1)}, 0, decimal.RequireFromString("1"), true)
	if err != nil {
		t.Fatal(err)
	}
	if got.CostReal.IsNegative() {
		t.Fatal(got.CostReal)
	}
}

func TestUsageChargeRequestIDKeepsExistingPrefix(t *testing.T) {
	got := usageChargeRequestID("compute", "compute:ci-1:1710000000000000000")
	if got != "compute:ci-1:1710000000000000000" {
		t.Fatalf("got %s", got)
	}
	if len(usageChargeRequestID("compute", strings.Repeat("a", 80))) > 64 {
		t.Fatal("ledger request id must fit varchar(64)")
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
	plan, err := CashOnly{}.Split(context.Background(), nil, 1, decimal.RequireFromString("1.25"), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Cash.Equal(decimal.RequireFromString("1.25")) || !plan.Gift.IsZero() {
		t.Fatalf("%+v", plan)
	}
}

func TestCashTakeDoesNotBookUnpaidCash(t *testing.T) {
	need := decimal.RequireFromString("7")
	got, err := cashTake(AccountSuspended, decimal.RequireFromString("10"), need, false)
	if err != nil || !got.IsZero() {
		t.Fatalf("suspended got %s err %v", got, err)
	}
	got, err = cashTake(AccountActive, decimal.RequireFromString("2"), need, false)
	if err != nil || !got.Equal(decimal.RequireFromString("2")) {
		t.Fatalf("partial got %s err %v", got, err)
	}
	if _, err := cashTake(AccountActive, decimal.RequireFromString("2"), need, true); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("strict err %v", err)
	}
	got, err = cashTake(AccountActive, decimal.RequireFromString("7"), need, true)
	if err != nil || !got.Equal(need) {
		t.Fatalf("full got %s err %v", got, err)
	}
}

func TestAllocateWalletsGiftThenBundleThenCash(t *testing.T) {
	gift := openWallet{ID: 1, Kind: WalletGift, Remaining: decimal.RequireFromString("2")}
	bundle := openWallet{ID: 2, Kind: WalletBundle, Remaining: decimal.RequireFromString("3")}
	takes, cash := allocateWallets(decimal.RequireFromString("7"), []openWallet{gift, bundle})
	if len(takes) != 2 {
		t.Fatalf("takes=%d", len(takes))
	}
	if !takes[0].Amount.Equal(decimal.RequireFromString("2")) || takes[0].Kind != WalletGift {
		t.Fatalf("gift take %+v", takes[0])
	}
	if !takes[1].Amount.Equal(decimal.RequireFromString("3")) || takes[1].Kind != WalletBundle {
		t.Fatalf("bundle take %+v", takes[1])
	}
	if !cash.Equal(decimal.RequireFromString("2")) {
		t.Fatalf("cash=%s", cash)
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

func TestFreezeShortageErrSeparatesPrepaidAndPostpay(t *testing.T) {
	if err := FreezeShortageErr(ModePrepaid, decimal.RequireFromString("100")); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("prepaid: %v", err)
	}
	if err := FreezeShortageErr(ModePostpay, decimal.Zero); !errors.Is(err, ErrInsufficientBalance) {
		t.Fatalf("postpay limit 0: %v", err)
	}
	if err := FreezeShortageErr(ModePostpay, decimal.RequireFromString("10")); !errors.Is(err, ErrCreditLimitExceeded) {
		t.Fatalf("postpay: %v", err)
	}
	if !FreezeCreditRoom(ModePostpay, decimal.RequireFromString("10")).Equal(decimal.RequireFromString("10")) {
		t.Fatal("room")
	}
	if !FreezeCreditRoom(ModePrepaid, decimal.RequireFromString("10")).IsZero() {
		t.Fatal("prepaid must not use credit_limit as overdraft")
	}
}

func TestSettleFromUsageFailedEventReleases(t *testing.T) {
	kind, reason := settleFromUsage(UsageFact{StatusCode: 504, PromptTokens: 3, TotalTokens: 3}, Hold{Status: HoldActive})
	if kind != settleRelease || reason != "upstream_failed" {
		t.Fatalf("kind=%d reason=%s", kind, reason)
	}
	kind, _ = settleFromUsage(UsageFact{StatusCode: 502, TotalTokens: 9}, Hold{Status: HoldReleased})
	if kind != settleSkip {
		t.Fatalf("already released hold must skip, kind=%d", kind)
	}
}

func TestSettleFromUsageDisconnectWithTokensCharges(t *testing.T) {
	kind, _ := settleFromUsage(UsageFact{
		StatusCode:       200,
		UsageIncomplete:  true,
		PromptTokens:     4,
		CompletionTokens: 6,
		TotalTokens:      10,
	}, Hold{Status: HoldActive})
	if kind != settleCharge {
		t.Fatalf("200 disconnect with tokens must Charge, kind=%d", kind)
	}
}

func TestSettleFromUsageIncompleteZeroTokensReleases(t *testing.T) {
	kind, reason := settleFromUsage(UsageFact{StatusCode: 200, UsageIncomplete: true}, Hold{Status: HoldActive})
	if kind != settleRelease || reason != "usage_incomplete" {
		t.Fatalf("kind=%d reason=%s", kind, reason)
	}
}
