package commerce

import (
	"testing"

	"token_system/internal/catalog"

	"github.com/shopspring/decimal"
)

func TestOrderTimelineIncludesPaidAndCompleted(t *testing.T) {
	o := Order{Status: OrderCompleted, HasPaid: true, HasComplete: true}
	steps := orderTimeline(o)
	if len(steps) < 3 {
		t.Fatalf("steps=%d", len(steps))
	}
	if !steps[1].Done || !steps[2].Done {
		t.Fatalf("%+v", steps)
	}
}

func TestMapErrorCodes(t *testing.T) {
	status, code, _ := MapError(ErrOrderPaymentRequired)
	if status != 402 || code != "ORDER_PAYMENT_REQUIRED" {
		t.Fatalf("%d %s", status, code)
	}
	status, code, _ = MapError(catalog.ErrBindingViolation)
	if status != 400 || code != "BUNDLE_BINDING_VIOLATION" {
		t.Fatalf("bind %d %s", status, code)
	}
	status, code, _ = MapError(catalog.ErrInventory)
	if status != 400 || code != "INSUFFICIENT_RESOURCE_INVENTORY" {
		t.Fatalf("inv %d %s", status, code)
	}
	status, code, _ = MapError(catalog.ErrOffShelf)
	if status != 400 || code != "SKU_OFF_SHELF" {
		t.Fatalf("shelf %d %s", status, code)
	}
	status, code, _ = MapError(catalog.ErrNotDeliveryReady)
	if status != 400 || code != "DELIVERY_NOT_READY" {
		t.Fatalf("delivery %d %s", status, code)
	}
}

func TestBillNoStablePerTenantPeriod(t *testing.T) {
	start, _, err := ParsePeriod("2026-09", nil)
	if err != nil {
		t.Fatal(err)
	}
	if billNo(3, start, CycleMonthly) != "BILL3-202609" {
		t.Fatal(billNo(3, start, CycleMonthly))
	}
}

func TestReconAmountUsesThreshold(t *testing.T) {
	threshold := decimal.New(1, -8)
	if !CompareMoney(decimal.RequireFromString("10.00000000"), decimal.RequireFromString("10.00000000"), threshold) {
		t.Fatal("equal")
	}
}
