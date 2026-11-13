package inventory

import (
	"errors"
	"testing"
	"time"
)

var summaryNow = time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)

func TestSummaryStorageSellableMatchesHandCount(t *testing.T) {
	snap := Snapshot{
		Storage: []StorageTarget{{
			ID: 7, ClusterRef: "c1", StorageClass: "vast", Protocol: "nfs",
			CapacityTotalGB: 5000, CapacityFreeGB: 1000, Reachable: true,
			ObservedAt: summaryNow.Add(-12 * time.Second),
		}},
	}
	holds := []Hold{
		{Holder: "i-1", Kind: KindStorage, TargetID: 7, Amount: 150},
		{Holder: "i-2", Kind: KindStorage, TargetID: 7, Amount: 50},
		{Holder: "i-3", Kind: KindNetwork, TargetID: 7, Amount: 999}, // other kind: must not count
	}
	got := BuildSummary(snap, holds, summaryNow, DefaultMaxAge, 10)
	if len(got.Storage) != 1 {
		t.Fatalf("storage rows = %d", len(got.Storage))
	}
	row := got.Storage[0]
	// free 1000, held 150+50, watermark 10% of free = 100 -> 1000-200-100 = 700
	if row.ReservedGB != 200 || row.WatermarkGB != 100 || row.SellableGB != 700 {
		t.Fatalf("reserved/watermark/sellable = %d/%d/%d, want 200/100/700", row.ReservedGB, row.WatermarkGB, row.SellableGB)
	}
	if !row.Fresh || row.AgeSec != 12 || row.State != StateOK || !row.Attached {
		t.Fatalf("fresh=%v age=%d state=%s attached=%v", row.Fresh, row.AgeSec, row.State, row.Attached)
	}
	if got.MaxAgeSec != 60 || got.WatermarkPct != 10 {
		t.Fatalf("max age %d watermark %d", got.MaxAgeSec, got.WatermarkPct)
	}

	// The summary must agree with the allocator: 700 fits, 701 does not.
	q := Query{Need: 700, Now: summaryNow, MaxAge: DefaultMaxAge, WatermarkPct: 10}
	if _, err := ChooseStorage(snap.Storage, nil, holds, q); err != nil {
		t.Fatalf("700 must fit: %v", err)
	}
	q.Need = 701
	if _, err := ChooseStorage(snap.Storage, nil, holds, q); !errors.Is(err, ErrNoCapacity) {
		t.Fatalf("701 must not fit, got %v", err)
	}
}

func TestSummaryStaleAndUnreachableTakeNoPartInAllocation(t *testing.T) {
	old := summaryNow.Add(-DefaultMaxAge - time.Second)
	snap := Snapshot{Storage: []StorageTarget{
		{ID: 1, ClusterRef: "c1", StorageClass: "a", Protocol: "nfs", CapacityFreeGB: 1000, Reachable: true, ObservedAt: old},
		{ID: 2, ClusterRef: "c1", StorageClass: "b", Protocol: "nfs", CapacityFreeGB: 1000, Reachable: false, ObservedAt: summaryNow},
		{ID: 3, ClusterRef: "c1", StorageClass: "c", Protocol: "nfs", CapacityFreeGB: 1000, Reachable: true, ObservedAt: summaryNow.Add(-DefaultMaxAge)},
	}}
	got := BuildSummary(snap, nil, summaryNow, DefaultMaxAge, 10)
	by := map[int64]StorageSummary{}
	for _, r := range got.Storage {
		by[r.ID] = r
	}
	if r := by[1]; r.Fresh || r.State != StateStale || r.SellableGB != 0 {
		t.Fatalf("stale row: %+v", r)
	}
	if r := by[2]; !r.Fresh || r.State != StateUnreachable || r.SellableGB != 0 {
		t.Fatalf("unreachable row: %+v", r)
	}
	// exactly MaxAge old is still fresh, one second more is not (same boundary as Fresh)
	if r := by[3]; !r.Fresh || r.State != StateOK || r.SellableGB != 900 {
		t.Fatalf("boundary row: %+v", r)
	}
}

func TestSummaryStorageNeedsAFreshHealthyFabric(t *testing.T) {
	snap := Snapshot{
		Storage: []StorageTarget{
			{ID: 1, ClusterRef: "c1", StorageClass: "a", Protocol: "nfs", Fabric: "ib", NetworkID: "pk1", CapacityFreeGB: 100, Reachable: true, ObservedAt: summaryNow},
			{ID: 2, ClusterRef: "c1", StorageClass: "b", Protocol: "nfs", Fabric: "ib", NetworkID: "pk2", CapacityFreeGB: 100, Reachable: true, ObservedAt: summaryNow},
		},
		Network: []NetworkTarget{
			{ID: 1, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 1000, Healthy: true, ObservedAt: summaryNow},
		},
	}
	got := BuildSummary(snap, nil, summaryNow, DefaultMaxAge, 10)
	if r := got.Storage[0]; r.State != StateOK || r.SellableGB != 90 {
		t.Fatalf("attached: %+v", r)
	}
	if r := got.Storage[1]; r.State != StateDetached || r.Attached || r.SellableGB != 0 {
		t.Fatalf("detached: %+v", r)
	}
}

func TestSummaryNetworkSellable(t *testing.T) {
	snap := Snapshot{Network: []NetworkTarget{
		{ID: 4, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true, ObservedAt: summaryNow.Add(-5 * time.Second)},
		{ID: 5, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk2", BandwidthMbps: 10000, Healthy: false, ObservedAt: summaryNow},
		{ID: 6, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk3", BandwidthMbps: 10000, Healthy: true, ObservedAt: summaryNow.Add(-2 * time.Minute)},
	}}
	holds := []Hold{{Holder: "i-1", Kind: KindNetwork, TargetID: 4, Amount: 2500}}
	got := BuildSummary(snap, holds, summaryNow, DefaultMaxAge, 10)
	r := got.Network[0]
	// 10000 - 2500 held - 1000 watermark
	if r.NetworkID != "pk1" || r.ReservedMbps != 2500 || r.WatermarkMbps != 1000 || r.SellableMbps != 6500 || r.State != StateOK {
		t.Fatalf("pk1: %+v", r)
	}
	if r := got.Network[1]; r.State != StateUnhealthy || r.SellableMbps != 0 {
		t.Fatalf("pk2: %+v", r)
	}
	if r := got.Network[2]; r.State != StateStale || r.Fresh || r.SellableMbps != 0 {
		t.Fatalf("pk3: %+v", r)
	}
}

func TestSummaryGPUGroupsByNodeAndCountsStates(t *testing.T) {
	dev := func(id, node, model, status string, at time.Time) GPUDevice {
		return GPUDevice{ClusterRef: "c1", NodeName: node, UUID: id, Model: model, MemoryGB: 80, Status: status, ObservedAt: at}
	}
	fresh := summaryNow.Add(-3 * time.Second)
	snap := Snapshot{GPUs: []GPUDevice{
		dev("g1", "node-b", "A100", "idle", fresh),
		dev("g2", "node-a", "A100", "idle", fresh),
		dev("g3", "node-a", "A100", "allocated", fresh),
		dev("g4", "node-a", "A100", "unhealthy", fresh),
		dev("g5", "node-a", "A100", "draining", fresh),
		dev("g6", "node-a", "A100", "ready", fresh), // alias of idle
		dev("g7", "node-c", "H100", "idle", summaryNow.Add(-5*time.Minute)),
	}}
	got := BuildSummary(snap, nil, summaryNow, DefaultMaxAge, 10).GPU
	if len(got.Groups) != 3 {
		t.Fatalf("groups = %+v", got.Groups)
	}
	a := got.Groups[0]
	if a.NodeName != "node-a" || a.Total != 5 || a.Idle != 2 || a.Allocated != 1 || a.Unhealthy != 1 || a.Draining != 1 || a.Sellable != 2 || !a.Fresh || a.AgeSec != 3 || a.MemoryGB != 80 {
		t.Fatalf("node-a: %+v", a)
	}
	if b := got.Groups[1]; b.NodeName != "node-b" || b.Idle != 1 || b.Sellable != 1 {
		t.Fatalf("node-b: %+v", b)
	}
	// stale: the idle card exists but is not sellable
	if c := got.Groups[2]; c.NodeName != "node-c" || c.Idle != 1 || c.Fresh || c.Sellable != 0 {
		t.Fatalf("node-c: %+v", c)
	}
	if got.Total != 7 || got.Idle != 4 || got.Allocated != 1 || got.Unhealthy != 1 || got.Draining != 1 || got.Sellable != 3 {
		t.Fatalf("totals: %+v", got)
	}
}

func TestSummaryEmptyIsNotNull(t *testing.T) {
	got := BuildSummary(Snapshot{}, nil, summaryNow, DefaultMaxAge, 10)
	if got.Storage == nil || got.Network == nil || got.GPU.Groups == nil {
		t.Fatalf("empty summary must serialize as [] not null: %+v", got)
	}
}

func TestCoverageKeyIgnoresCaseAndSpace(t *testing.T) {
	if CoverageKey(" Local ", "SIM-a100") != CoverageKey("local", "sim-A100 ") {
		t.Fatal("keys must match regardless of case and surrounding space")
	}
	if CoverageKey("a", "bc") == CoverageKey("ab", "c") {
		t.Fatal("cluster and model must not run together")
	}
}
