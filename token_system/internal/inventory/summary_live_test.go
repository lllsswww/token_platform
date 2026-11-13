//go:build live

package inventory_test

import (
	"context"
	"testing"
	"time"

	"token_system/internal/inventory"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server. The database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13308)/inv1b?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/inventory -run Live -v
//
// It checks that the summary read from real tables agrees with what a
// reservation does: free 1000, hold 200, watermark 10% -> 700 sellable.
func TestLiveSummaryAgreesWithReservations(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	const cluster = "sum-live"
	cleanup := func() {
		for _, q := range []string{
			"DELETE FROM inventory_hold WHERE holder LIKE 'sum-live-%'",
			"DELETE FROM cluster_storage WHERE cluster_ref = '" + cluster + "'",
			"DELETE FROM cluster_network WHERE cluster_ref = '" + cluster + "'",
			"DELETE FROM cluster_gpu WHERE cluster_ref = '" + cluster + "'",
		} {
			if _, err := st.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	cleanup()
	defer cleanup() // runs before st.Close (deferred earlier)

	ctx := context.Background()
	db := &inventory.DB{SQL: st.DB}
	err = db.Apply(ctx, inventory.Report{
		ClusterRef: cluster,
		Storage: []inventory.StorageTarget{{
			StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 5000, CapacityFreeGB: 1000, Reachable: true,
		}},
		Network: []inventory.NetworkTarget{{Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true}},
		GPUs: []inventory.GPUDevice{
			{UUID: "sum-live-g1", NodeName: "node-a", Model: "SumLive", MemoryGB: 80, Status: "idle"},
			{UUID: "sum-live-g2", NodeName: "node-a", Model: "SumLive", MemoryGB: 80, Status: "allocated"},
			{UUID: "sum-live-g3", NodeName: "node-b", Model: "SumLive", MemoryGB: 80, Status: "idle"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	mine := func(s inventory.Summary) (inventory.StorageSummary, inventory.NetworkSummary, []inventory.GPUGroup) {
		var stor inventory.StorageSummary
		var net inventory.NetworkSummary
		var gpus []inventory.GPUGroup
		for _, r := range s.Storage {
			if r.ClusterRef == cluster {
				stor = r
			}
		}
		for _, r := range s.Network {
			if r.ClusterRef == cluster {
				net = r
			}
		}
		for _, g := range s.GPU.Groups {
			if g.ClusterRef == cluster {
				gpus = append(gpus, g)
			}
		}
		return stor, net, gpus
	}

	// no holds yet: 1000 free, 100 watermark
	sum, err := db.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stor, net, gpus := mine(sum)
	if stor.ReservedGB != 0 || stor.WatermarkGB != 100 || stor.SellableGB != 900 || stor.State != inventory.StateOK {
		t.Fatalf("before holds: %+v", stor)
	}
	if net.SellableMbps != 9000 || net.State != inventory.StateOK {
		t.Fatalf("network: %+v", net)
	}
	if len(gpus) != 2 || gpus[0].NodeName != "node-a" || gpus[0].Idle != 1 || gpus[0].Allocated != 1 || gpus[1].Idle != 1 || !gpus[0].Fresh {
		t.Fatalf("gpus: %+v", gpus)
	}

	// two real reservations, 150 + 50
	for i, need := range []int{150, 50} {
		holder := []string{"sum-live-1", "sum-live-2"}[i]
		if _, err := db.ReserveStorage(ctx, inventory.Query{ClusterRef: cluster, StorageClass: "vast", Holder: holder, Need: need}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ReserveNetwork(ctx, inventory.Query{ClusterRef: cluster, Fabric: "ib", NetworkID: "pk1", Holder: "sum-live-3", Need: 2500}); err != nil {
		t.Fatal(err)
	}
	sum, err = db.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stor, net, _ = mine(sum)
	if stor.ReservedGB != 200 || stor.WatermarkGB != 100 || stor.SellableGB != 700 {
		t.Fatalf("after holds: reserved/watermark/sellable = %d/%d/%d, want 200/100/700", stor.ReservedGB, stor.WatermarkGB, stor.SellableGB)
	}
	if net.ReservedMbps != 2500 || net.SellableMbps != 6500 {
		t.Fatalf("network after hold: %+v", net)
	}
	// the allocator agrees: 700 fits, 701 does not
	if _, err := db.ReserveStorage(ctx, inventory.Query{ClusterRef: cluster, StorageClass: "vast", Holder: "sum-live-4", Need: 701}); err == nil {
		t.Fatal("701 GB must not fit")
	}
	if _, err := db.ReserveStorage(ctx, inventory.Query{ClusterRef: cluster, StorageClass: "vast", Holder: "sum-live-5", Need: 700}); err != nil {
		t.Fatalf("700 GB must fit: %v", err)
	}

	// coverage is keyed without regard to case
	cover, err := db.GPUCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if at, ok := cover[inventory.CoverageKey("sum-live-other", "sumlive")]; ok {
		t.Fatalf("different cluster name must not match: %v", at)
	}
	if at, ok := cover[inventory.CoverageKey("Sum-Live", "SUMLIVE")]; !ok || time.Since(at) > time.Minute {
		t.Fatalf("coverage missing or old: %v %v", at, ok)
	}

	// a minute and a bit later without a new report everything is stale and unsellable
	late := &inventory.DB{SQL: st.DB, Now: func() time.Time { return time.Now().Add(inventory.DefaultMaxAge + 5*time.Second) }}
	sum, err = late.Summary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	stor, net, gpus = mine(sum)
	if stor.State != inventory.StateStale || stor.SellableGB != 0 || stor.Fresh {
		t.Fatalf("stale storage: %+v", stor)
	}
	if net.State != inventory.StateStale || net.SellableMbps != 0 {
		t.Fatalf("stale network: %+v", net)
	}
	for _, g := range gpus {
		if g.Fresh || g.Sellable != 0 {
			t.Fatalf("stale gpu group: %+v", g)
		}
	}
}
