package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"token_system/internal/inventory"
)

func TestObservedProvisionUsesReportedTarget(t *testing.T) {
	now := time.Now()
	book := &inventory.Memory{MaxAge: time.Hour, Now: func() time.Time { return now }}
	if err := book.Apply(inventory.Report{
		ClusterRef: "c1",
		ObservedAt: now,
		Storage: []inventory.StorageTarget{{
			StorageClass: "ceph", Protocol: "rbd", Fabric: "ethernet", NetworkID: "vlan-7",
			Endpoint: "mon.local:6789", CapacityFreeGB: 1000, Reachable: true,
		}},
		Network: []inventory.NetworkTarget{{
			Fabric: "ethernet", NetworkID: "vlan-7", BandwidthMbps: 10000, Healthy: true,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	ctx := inventory.WithCluster(context.Background(), "c1")
	storage := ObservedStorage{Book: book}
	id, raw, err := storage.Provision(ctx, 9, SKU{SKUCode: "sku-storage-100g"}, Spec{CapacityGB: 100, StorageClass: "ceph"})
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	if spec["provider"] != "observed" || spec["endpoint"] != "mon.local:6789" || spec["fabric"] != "ethernet" {
		t.Fatalf("spec %s", raw)
	}
	network := ObservedNetwork{Book: book}
	if _, _, err := network.Provision(ctx, 9, SKU{SKUCode: "sku-net-1g"}, Spec{BandwidthMbps: 1000}); err != nil {
		t.Fatal(err)
	}
	if err := storage.Release(ctx, id); err != nil {
		t.Fatal(err)
	}
}

func TestProvisionOrderPutsNetworkBeforeGPU(t *testing.T) {
	plan := []PlanItem{
		{SKUCode: "gpu", ResourceType: TypeCompute},
		{SKUCode: "disk", ResourceType: TypeStorage},
		{SKUCode: "net", ResourceType: TypeNetwork},
		{SKUCode: "token", ResourceType: TypeToken},
	}
	got := orderedPlan(plan)
	want := []string{TypeNetwork, TypeStorage, TypeCompute, TypeToken}
	for i, item := range got {
		if item.ResourceType != want[i] {
			t.Fatalf("order[%d]=%s want %s", i, item.ResourceType, want[i])
		}
	}
}

func TestPlanClusterRejectsConflict(t *testing.T) {
	s := &Service{}
	_, err := s.planCluster(context.Background(), []PlanItem{
		{ResourceType: TypeStorage, SpecJSON: json.RawMessage(`{"cluster_ref":"net-cluster"}`)},
		{ResourceType: TypeCompute, SpecJSON: json.RawMessage(`{"cluster_ref":"gpu-cluster"}`)},
	})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("conflict err %v", err)
	}
	got, err := s.planCluster(context.Background(), []PlanItem{
		{ResourceType: TypeCompute, SpecJSON: json.RawMessage(`{"cluster_ref":"gpu-cluster"}`)},
		{ResourceType: TypeNetwork, SpecJSON: json.RawMessage(`{"cluster_ref":"GPU-CLUSTER"}`)},
	})
	if err != nil || got != "gpu-cluster" {
		t.Fatalf("anchor %q %v", got, err)
	}
}

type stubBook struct{ err error }

func (s stubBook) ReserveStorage(context.Context, inventory.Query) (inventory.StorageTarget, error) {
	return inventory.StorageTarget{}, s.err
}
func (s stubBook) ReserveNetwork(context.Context, inventory.Query) (inventory.NetworkTarget, error) {
	return inventory.NetworkTarget{}, s.err
}
func (s stubBook) Release(context.Context, string) error { return nil }
func (s stubBook) Snapshot(context.Context) (inventory.Snapshot, error) {
	return inventory.Snapshot{}, nil
}

func TestObservedOutageIsNotEmptyStock(t *testing.T) {
	_, _, err := (ObservedStorage{Book: stubBook{err: errors.New("mysql down")}}).Provision(context.Background(), 1, SKU{}, Spec{CapacityGB: 1})
	if err == nil || errors.Is(err, ErrInventory) {
		t.Fatalf("outage %v", err)
	}
	_, _, err = (ObservedStorage{Book: stubBook{err: inventory.ErrNoCapacity}}).Provision(context.Background(), 1, SKU{}, Spec{CapacityGB: 1})
	if !errors.Is(err, ErrInventory) {
		t.Fatalf("capacity %v", err)
	}
}

func TestUndoErrorMarksPartial(t *testing.T) {
	err := applyUndos([]func() error{
		func() error { return nil },
		func() error { return ErrInventory },
	})
	if statusAfterUndo(err) != JobPartial {
		t.Fatalf("status %s err %v", statusAfterUndo(err), err)
	}
	if statusAfterUndo(nil) != JobRolledBack {
		t.Fatal(statusAfterUndo(nil))
	}
}
