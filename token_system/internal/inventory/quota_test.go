package inventory

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestQuotaCapFormula(t *testing.T) {
	cases := []struct {
		total int
		ratio float64
		pct   int
		want  int
	}{
		{1000, 0, 10, 900},    // unset ratio = 1.0
		{1000, 1, 10, 900},    // total * (1 - 10%)
		{1000, 1.5, 10, 1350}, // overcommit applies before the watermark
		{1000, 0.5, 10, 450},  // under-commit is allowed
		{1000, 1, 0, 1000},    // no watermark
		{1000, 1, 100, 0},     // everything held back
		{0, 1, 10, 0},
		{-5, 1, 10, 0},
		{999, 1, 10, 899}, // rounds down: 899.1
	}
	for _, c := range cases {
		if got := QuotaCap(c.total, c.ratio, c.pct); got != c.want {
			t.Errorf("QuotaCap(%d,%v,%d)=%d want %d", c.total, c.ratio, c.pct, got, c.want)
		}
	}
}

func TestStorageSellableObservedIsUnchanged(t *testing.T) {
	// The pre-1C formula, written out: free 1000, held 200, watermark 10% of free.
	tg := StorageTarget{CapacityTotalGB: 5000, CapacityFreeGB: 1000}
	if got := StorageSellable(tg, 200, 10); got != 700 {
		t.Fatalf("observed sellable %d want 700", got)
	}
	if got := Sellable(1000, 200, WatermarkOf(1000, 10)); got != 700 {
		t.Fatalf("legacy helper %d", got)
	}
	tg.Accounting = AccountingObserved
	if got := StorageSellable(tg, 200, 10); got != 700 {
		t.Fatalf("explicit observed %d want 700", got)
	}
}

func TestStorageSellableQuotaIgnoresPhysicalWrites(t *testing.T) {
	// total 1000 GB, 10% watermark: a quota of 900 GB, minus what is held.
	tg := StorageTarget{CapacityTotalGB: 1000, CapacityFreeGB: 1000, Accounting: AccountingQuota}
	if got := StorageSellable(tg, 0, 10); got != 900 {
		t.Fatalf("empty target %d want 900", got)
	}
	if got := StorageSellable(tg, 100, 10); got != 800 {
		t.Fatalf("one 100 GB hold %d want 800", got)
	}
	// Customers write 500 GB into their slices: physical free falls to 500.
	// Observed accounting would now sell 500-100-50 = 350; quota must still say 800.
	tg.CapacityFreeGB = 500
	if got := StorageSellable(tg, 100, 10); got != 800 {
		t.Fatalf("after writes %d want 800 (no second deduction)", got)
	}
	obs := tg
	obs.Accounting = ""
	if got := StorageSellable(obs, 100, 10); got != 350 {
		t.Fatalf("observed after writes %d want 350", got)
	}
	// Physical free below the watermark of the total: refuse new slices.
	tg.CapacityFreeGB = 99
	if got := StorageSellable(tg, 0, 10); got != 0 {
		t.Fatalf("under watermark %d want 0", got)
	}
	tg.CapacityFreeGB = 100
	if got := StorageSellable(tg, 0, 10); got != 900 {
		t.Fatalf("at watermark %d want 900", got)
	}
	// Overcommit 1.5 lifts the quota; holds can exceed an old smaller quota.
	tg.OvercommitRatio = 1.5
	tg.CapacityFreeGB = 1000
	if got := StorageSellable(tg, 1000, 10); got != 350 {
		t.Fatalf("overcommit %d want 350", got)
	}
	if got := StorageSellable(tg, 5000, 10); got != 0 {
		t.Fatalf("over-held target %d want 0", got)
	}
}

func TestNetworkSellableQuota(t *testing.T) {
	obs := NetworkTarget{BandwidthMbps: 10000}
	if got := NetworkSellable(obs, 1000, 10); got != 8000 {
		t.Fatalf("observed %d want 8000", got)
	}
	q := NetworkTarget{BandwidthMbps: 10000, Accounting: AccountingQuota, OvercommitRatio: 2}
	if got := NetworkSellable(q, 1000, 10); got != 17000 {
		t.Fatalf("quota x2 %d want 17000", got)
	}
}

func TestValidateAccounting(t *testing.T) {
	for _, mode := range []string{"", "observed", "quota", " QUOTA "} {
		if _, err := ValidateAccounting(mode, 1); err != nil {
			t.Errorf("mode %q: %v", mode, err)
		}
	}
	if m, _ := ValidateAccounting(" Quota ", 0); m != AccountingQuota {
		t.Fatalf("normalized %q", m)
	}
	for _, bad := range []struct {
		mode  string
		ratio float64
	}{{"fifo", 1}, {"quota", -1}, {"quota", 11}} {
		if _, err := ValidateAccounting(bad.mode, bad.ratio); !errors.Is(err, ErrBadAccounting) {
			t.Errorf("%+v err %v", bad, err)
		}
	}
	m := &Memory{}
	err := m.Apply(Report{ClusterRef: "c", Storage: []StorageTarget{{StorageClass: "x", Protocol: "nfs", Accounting: "bogus"}}})
	if !errors.Is(err, ErrBadAccounting) {
		t.Fatalf("memory apply %v", err)
	}
}

func quotaBook(now time.Time) *Memory {
	m := &Memory{MaxAge: time.Hour, WatermarkPct: 10, Now: func() time.Time { return now }}
	_ = m.Apply(Report{
		ClusterRef: "c1",
		ObservedAt: now,
		Storage: []StorageTarget{{
			StorageClass: "vast", Protocol: "nfs", Fabric: "ib", NetworkID: "pk1",
			CapacityTotalGB: 1000, CapacityFreeGB: 1000, Reachable: true, Accounting: AccountingQuota,
		}},
		Network: []NetworkTarget{{Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true}},
	})
	return m
}

func TestQuotaReserveReleaseAndWrites(t *testing.T) {
	now := time.Now()
	book := quotaBook(now)
	ctx := context.Background()
	sellable := func() int {
		sum, err := book.Summary(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return sum.Storage[0].SellableGB
	}
	if got := sellable(); got != 900 {
		t.Fatalf("start %d", got)
	}
	if _, err := book.ReserveStorage(ctx, Query{ClusterRef: "c1", Holder: "st-1", Need: 100}); err != nil {
		t.Fatal(err)
	}
	if got := sellable(); got != 800 {
		t.Fatalf("after one slice %d want 800", got)
	}
	// The customer writes 60 GB. A later report (without accounting) lowers
	// free; the quota mode must survive the report and sellable must not move.
	if err := book.Apply(Report{ClusterRef: "c1", ObservedAt: now, Storage: []StorageTarget{{
		StorageClass: "vast", Protocol: "nfs", Fabric: "ib", NetworkID: "pk1",
		CapacityTotalGB: 1000, CapacityFreeGB: 940, Reachable: true,
	}}}); err != nil {
		t.Fatal(err)
	}
	if got := sellable(); got != 800 {
		t.Fatalf("after physical writes %d want 800 (no double deduction)", got)
	}
	if err := book.Release(ctx, "st-1"); err != nil {
		t.Fatal(err)
	}
	if got := sellable(); got != 900 {
		t.Fatalf("after release %d want 900", got)
	}
	// Quota is a hard ceiling: 900 GB fits, one more does not.
	if _, err := book.ReserveStorage(ctx, Query{ClusterRef: "c1", Holder: "st-big", Need: 900}); err != nil {
		t.Fatal(err)
	}
	if _, err := book.ReserveStorage(ctx, Query{ClusterRef: "c1", Holder: "st-more", Need: 1}); !errors.Is(err, ErrNoCapacity) {
		t.Fatalf("beyond quota %v", err)
	}
}

func TestQuotaRefusesWhenPhysicalFreeUnderWatermark(t *testing.T) {
	now := time.Now()
	book := quotaBook(now)
	if err := book.Apply(Report{ClusterRef: "c1", ObservedAt: now, Storage: []StorageTarget{{
		StorageClass: "vast", Protocol: "nfs", Fabric: "ib", NetworkID: "pk1",
		CapacityTotalGB: 1000, CapacityFreeGB: 90, Reachable: true,
	}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := book.ReserveStorage(context.Background(), Query{ClusterRef: "c1", Holder: "st-x", Need: 1}); !errors.Is(err, ErrNoCapacity) {
		t.Fatalf("under watermark %v", err)
	}
}

func TestSummaryCarriesAccounting(t *testing.T) {
	now := time.Now()
	book := quotaBook(now)
	sum, _ := book.Summary(context.Background())
	if sum.Storage[0].Accounting != AccountingQuota || sum.Storage[0].WatermarkGB != 100 {
		t.Fatalf("storage row %+v", sum.Storage[0])
	}
	if sum.Network[0].SellableMbps != 9000 {
		t.Fatalf("network sellable %d", sum.Network[0].SellableMbps)
	}
}

func TestMatchHelpersFollowChooseRules(t *testing.T) {
	st := StorageTarget{ClusterRef: "c1", StorageClass: "VAST", Fabric: "IB", NetworkID: "pk1"}
	if !MatchStorage(st, "", "", "", "") || !MatchStorage(st, "c1", "vast", "ib", "pk1") {
		t.Fatal("expected match")
	}
	if MatchStorage(st, "c2", "", "", "") || MatchStorage(st, "", "", "", "pk2") {
		t.Fatal("unexpected match")
	}
	nt := NetworkTarget{ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1"}
	if !MatchNetwork(nt, "c1", "IB", "") || MatchNetwork(nt, "", "roce", "") {
		t.Fatal("network match")
	}
}
