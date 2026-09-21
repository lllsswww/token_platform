package commerce

import (
	"testing"
	"time"
)

func TestDecideArrearsGraceThenSuspend(t *testing.T) {
	now := time.Date(2026, 9, 21, 12, 0, 0, 0, time.UTC)
	due := now.Add(-24 * time.Hour)
	tenant := TenantArrearsState{ID: 1, Status: TenantActive, GraceDays: -1}
	d := DecideArrears(now, tenant, []UnpaidBill{{BillNo: "B1", TenantID: 1, DueAt: due, Status: BillBilled}}, 7)
	if d.Skip || d.TenantStatus != TenantGracePeriod || len(d.MarkOverdue) != 1 {
		t.Fatalf("%+v", d)
	}
	past := now.Add(-10 * 24 * time.Hour)
	d2 := DecideArrears(now, TenantArrearsState{ID: 1, Status: TenantGracePeriod, GraceDays: -1}, []UnpaidBill{
		{BillNo: "B1", TenantID: 1, DueAt: past, Status: BillOverdue},
	}, 7)
	if d2.TenantStatus != TenantSuspended || d2.Reason != ReasonArrears {
		t.Fatalf("%+v", d2)
	}
}

func TestDecideArrearsSkipsManualSuspend(t *testing.T) {
	now := time.Now()
	d := DecideArrears(now, TenantArrearsState{ID: 2, Status: TenantSuspended, StatusReason: ReasonManual, GraceDays: -1}, []UnpaidBill{
		{BillNo: "B2", TenantID: 2, DueAt: now.Add(-48 * time.Hour), Status: BillBilled},
	}, 7)
	if !d.Skip {
		t.Fatalf("manual suspend must not be overwritten: %+v", d)
	}
}

func TestDecideArrearsDoesNotTouchFutureDue(t *testing.T) {
	now := time.Now()
	d := DecideArrears(now, TenantArrearsState{ID: 3, Status: TenantActive, GraceDays: -1}, []UnpaidBill{
		{BillNo: "B3", TenantID: 3, DueAt: now.Add(48 * time.Hour), Status: BillBilled},
	}, 7)
	if d.TenantStatus != "" || len(d.MarkOverdue) != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestBillAmountLockedIncludesOverdue(t *testing.T) {
	if !billAmountLocked(BillOverdue) || !billAmountLocked(BillBilled) || billAmountLocked(BillUnbilled) {
		t.Fatal("lock set")
	}
}
