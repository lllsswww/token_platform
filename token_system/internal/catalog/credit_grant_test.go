package catalog

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestBundleTokenCreditReadsAmountStrAfterPlanJSON(t *testing.T) {
	items := []PlanItem{
		{ResourceType: TypeToken, BillingMode: BillSubscription, OrderItemID: 7, AmountStr: "100.00000000"},
		{ResourceType: TypeCompute, BillingMode: BillSubscription, OrderItemID: 8, AmountStr: "10.00000000"},
		{ResourceType: TypeToken, BillingMode: BillMetered, OrderItemID: 9, AmountStr: "50.00000000"},
		{ResourceType: TypeToken, BillingMode: BillSubscription, AmountStr: "20.00000000"},
	}
	got := bundleTokenCredit(items)
	if !got.Equal(decimal.RequireFromString("100")) {
		t.Fatalf("got %s", got)
	}
}

func TestBundleTokenCreditPrefersInMemoryAmount(t *testing.T) {
	items := []PlanItem{
		{ResourceType: TypeToken, BillingMode: BillSubscription, OrderItemID: 3, Amount: decimal.RequireFromString("12.5"), AmountStr: "1"},
	}
	got := bundleTokenCredit(items)
	if !got.Equal(decimal.RequireFromString("12.5")) {
		t.Fatalf("got %s", got)
	}
}

func TestPlanLineAmountIgnoresBlankAndNegative(t *testing.T) {
	if !planLineAmount(PlanItem{}).IsZero() {
		t.Fatal("blank")
	}
	if !planLineAmount(PlanItem{AmountStr: "-3"}).IsZero() {
		t.Fatal("negative")
	}
	if !planLineAmount(PlanItem{AmountStr: "nope"}).IsZero() {
		t.Fatal("invalid")
	}
}
