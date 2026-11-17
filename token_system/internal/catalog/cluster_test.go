package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"

	"token_system/internal/inventory"
)

func netTarget(id int64, cluster string, mbps int) inventory.NetworkTarget {
	return inventory.NetworkTarget{ID: id, ClusterRef: cluster, Fabric: "roce", NetworkID: "net-" + cluster, BandwidthMbps: mbps, Healthy: true, ObservedAt: reportNow}
}

func gpuGroup(cluster, node string, idle int, fresh bool) inventory.GPUGroup {
	return inventory.GPUGroup{ClusterRef: cluster, NodeName: node, Model: "H100", Total: 8, Idle: idle, Sellable: idle, Fresh: fresh}
}

// factsOf builds the facts the way the services do: the summary of the book
// plus the active pools, with node-level GPU groups when nodeGPU is set.
func factsOf(report, nodeGPU bool, storage []inventory.StorageTarget, network []inventory.NetworkTarget, groups []inventory.GPUGroup, pools ...poolFact) placementFacts {
	sum := summaryOf(storage, network, nil)
	sum.GPU.Groups = groups
	inventory.ApplyGPUHolds(&sum, nil)
	return placementFacts{Report: report, NodeGPU: nodeGPU, Sum: sum, Pools: pools}
}

func pool(id int64, cluster string, capacity, used int) poolFact {
	return poolFact{ID: id, Name: "pool-" + cluster, Cluster: cluster, GPUType: "H100", Capacity: capacity, Used: used, Active: true}
}

func orderItems(gpuCards int) []placementItem {
	return []placementItem{
		{SKUCode: "gpu-h100", Type: TypeCompute, Spec: Spec{GPUType: "H100", GPUCount: gpuCards}, Qty: 1},
		{SKUCode: "sto-100", Type: TypeStorage, Spec: Spec{CapacityGB: 100}, Qty: 1},
		{SKUCode: "net-100", Type: TypeNetwork, Spec: Spec{BandwidthMbps: 100}, Qty: 1},
	}
}

// Cluster A has GPU, storage and network, cluster B only GPU (and more of
// it): the only jointly sellable cluster is A.
func TestOnlyTheClusterWithEveryResourceIsChosen(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true), gpuGroup("B", "b1", 8, true), gpuGroup("B", "b2", 8, true)},
		pool(1, "A", 8, 0), pool(2, "B", 16, 0))
	got, err := chooseCluster(orderItems(4), f, "")
	if err != nil || got != "A" {
		t.Fatalf("cluster %q err=%v, want A", got, err)
	}
	// each resource is sellable in A and the verdict names B as incomplete
	verdicts := evaluateClusters(orderItems(4), f, clusterNames(f))
	byCluster := map[string]clusterVerdict{}
	for _, v := range verdicts {
		byCluster[v.Cluster] = v
	}
	if len(byCluster["A"].Missing) != 0 {
		t.Fatalf("A is missing %+v", byCluster["A"].Missing)
	}
	missingB := map[string]string{}
	for _, m := range byCluster["B"].Missing {
		missingB[m.Type] = m.Reason
	}
	if missingB[TypeStorage] != shortNone || missingB[TypeNetwork] != shortNone || len(missingB) != 2 {
		t.Fatalf("B missing %+v, want storage and network unreported", missingB)
	}
}

func TestNoJointClusterNamesTheMissingResource(t *testing.T) {
	// storage exists nowhere
	f := factsOf(true, true, nil,
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true)}, pool(1, "A", 8, 0))
	_, err := chooseCluster(orderItems(4), f, "")
	if !errors.Is(err, ErrNoJointCluster) || !errors.Is(err, ErrInventory) {
		t.Fatalf("err=%v, want ErrNoJointCluster (an inventory error)", err)
	}
	for _, want := range []string{"存储", "sto-100", "集群 A"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err.Error(), want)
		}
	}
	if strings.Contains(err.Error(), "网络（") || strings.Contains(err.Error(), "GPU（") {
		t.Fatalf("error blames resources that are available: %q", err.Error())
	}
	status, code, msg := MapError(err)
	if status != 400 || code != "NO_JOINT_CLUSTER" || strings.Contains(msg, "insufficient") {
		t.Fatalf("mapped to %d %s %q", status, code, msg)
	}
}

func TestSplitResourcesAcrossClustersAreNotJoint(t *testing.T) {
	// GPU only in A, storage and network only in B
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "B", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "B", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true)}, pool(1, "A", 8, 0))
	_, err := chooseCluster(orderItems(4), f, "")
	if !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("err=%v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "集群 A 缺 存储") || !strings.Contains(msg, "集群 B 缺 GPU") {
		t.Fatalf("each cluster should say what it lacks: %q", msg)
	}
}

// Two nodes with four idle cards each: an eight-card SKU has 0 units there.
func TestEightCardsOverTwoHalfNodesIsNotSellable(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 4, true), gpuGroup("A", "a2", 4, true)}, pool(1, "A", 64, 0))
	fit, _ := fitOf(orderItems(8)[0], "A", f)
	if fit.Units != 0 || fit.Reason != shortFull {
		t.Fatalf("8 cards over 4+4: %+v, want 0 units / full", fit)
	}
	if _, err := chooseCluster(orderItems(8), f, ""); !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("err=%v", err)
	}
	if fit, _ := fitOf(orderItems(4)[0], "A", f); fit.Units != 2 {
		t.Fatalf("4 cards over 4+4: %+v, want 2 units", fit)
	}
}

func TestStaleGPUReportMakesTheClusterUnsellable(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, false)}, pool(1, "A", 8, 0))
	fit, _ := fitOf(orderItems(1)[0], "A", f)
	if fit.Units != 0 || fit.Reason != shortStale {
		t.Fatalf("stale node: %+v", fit)
	}
	_, err := chooseCluster(orderItems(1), f, "")
	if !errors.Is(err, ErrNoJointCluster) || !strings.Contains(err.Error(), "上报已过期") {
		t.Fatalf("err=%v, want the stale report named", err)
	}
}

func TestMostHeadroomWinsAndTiesGoToTheFirstName(t *testing.T) {
	storage := []inventory.StorageTarget{target(1, "A", 1000, reportNow), target(2, "B", 1000, reportNow), target(3, "C", 1000, reportNow)}
	network := []inventory.NetworkTarget{netTarget(1, "A", 1000), netTarget(2, "B", 1000), netTarget(3, "C", 1000)}
	groups := []inventory.GPUGroup{gpuGroup("A", "a1", 4, true), gpuGroup("B", "b1", 8, true), gpuGroup("C", "c1", 8, true)}
	f := factsOf(true, true, storage, network, groups, pool(1, "A", 4, 0), pool(2, "B", 8, 0), pool(3, "C", 8, 0))
	// 4 cards: A has 1 unit, B and C 2; B and C tie, B comes first
	got, err := chooseCluster(orderItems(4), f, "")
	if err != nil || got != "B" {
		t.Fatalf("cluster %q err=%v, want B", got, err)
	}
}

// A cluster the order already names (a pinned pool or SKU) is the only
// candidate, whatever the others have.
func TestAnchorRestrictsTheChoice(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true), gpuGroup("B", "b1", 8, true)},
		pool(1, "A", 8, 0), pool(2, "B", 8, 0))
	if _, err := chooseCluster(orderItems(4), f, "B"); !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("anchored to B: err=%v, want no joint cluster", err)
	}
	if got, err := chooseCluster(orderItems(4), f, "a"); err != nil || got != "a" {
		t.Fatalf("anchored to a: %q err=%v (names compare without case)", got, err)
	}
}

// With neither report-mode storage nor node-level GPUs, storage and network do
// not bind an order to a cluster and the GPU pool decides, as before 1G.
func TestLegacyModeLeavesStorageAndNetworkOutOfIt(t *testing.T) {
	f := factsOf(false, false, nil, nil, nil, pool(1, "A", 8, 0))
	got, err := chooseCluster(orderItems(4), f, "")
	if err != nil || got != "A" {
		t.Fatalf("cluster %q err=%v, want A from the pool alone", got, err)
	}
	full := factsOf(false, false, nil, nil, nil, pool(1, "A", 8, 6))
	if _, err := chooseCluster(orderItems(4), full, ""); !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("a full pool: err=%v", err)
	}
	// a storage-only order has nothing to place
	got, err = chooseCluster(orderItems(4)[1:2], f, "")
	if err != nil || got != "" {
		t.Fatalf("storage only: %q err=%v, want no cluster", got, err)
	}
}

func TestPinnedPoolAndSKUClusterAreHonoured(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow), target(2, "B", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000), netTarget(2, "B", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true), gpuGroup("B", "b1", 8, true)},
		pool(1, "A", 8, 0), pool(2, "B", 8, 0))
	items := orderItems(4)
	items[0].Spec.PoolID = 2
	if got, err := chooseCluster(items, f, ""); err != nil || got != "B" {
		t.Fatalf("pool 2 lives in B: %q err=%v", got, err)
	}
	items = orderItems(4)
	items[1].Spec.ClusterRef = "A"
	items[0].Spec.PoolID = 2
	if _, err := chooseCluster(items, f, ""); !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("storage pinned to A, pool in B: err=%v", err)
	}
}

func TestSelectClusterIsInertWithoutPlacement(t *testing.T) {
	s := &Service{}
	got, err := s.selectCluster(context.Background(), []PlanItem{{SKUCode: "g", ResourceType: TypeCompute}}, nil, "keep")
	if err != nil || got != "keep" {
		t.Fatalf("%q %v: with report mode and node mode off the anchor is returned untouched", got, err)
	}
	if err := s.checkJointCluster(context.Background(), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestPlacementItemsUseTheSKUSpecWhenThePlanHasNone(t *testing.T) {
	byCode := map[string]SKU{"g": {SKUCode: "g", ResourceType: TypeCompute, SpecJSON: []byte(`{"gpu_type":"H100","gpu_count":4}`)}}
	items := placementItems([]PlanItem{{SKUCode: "g", ResourceType: TypeCompute}}, byCode)
	if len(items) != 1 || items[0].Spec.GPUCount != 4 || items[0].Spec.GPUType != "H100" {
		t.Fatalf("%+v", items)
	}
}

func TestBundleNeedsACommonClusterToGoOnSale(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 8, true), gpuGroup("B", "b1", 8, true)},
		pool(1, "A", 8, 0), pool(2, "B", 8, 0))
	if err := checkDeliverable(orderItems(4), f); err != nil {
		t.Fatalf("A can deliver all three: %v", err)
	}
	// a storage SKU pinned to a cluster that has no GPU pool at all
	items := orderItems(4)
	items[1].Spec.ClusterRef = "Z"
	err := checkDeliverable(items, f)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "存储") {
		t.Fatalf("err=%v, want an invalid-request error naming storage", err)
	}
	// a bundle of one constrained resource cannot disagree with itself
	if err := checkDeliverable(items[1:2], f); err != nil {
		t.Fatalf("single resource: %v", err)
	}
	// storage and network only exist in A while the bundle's GPU is pinned to B's pool
	items = orderItems(4)
	items[0].Spec.PoolID = 2
	if err := checkDeliverable(items, f); !errors.Is(err, ErrInvalid) {
		t.Fatalf("GPU pool in B, storage/network in A: err=%v", err)
	}
	// freshness and stock do not matter for a bundle, only the layout
	stale := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "A", 0, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "A", 1000)},
		[]inventory.GPUGroup{gpuGroup("A", "a1", 0, false)}, pool(1, "A", 8, 8))
	if err := checkDeliverable(orderItems(4), stale); err != nil {
		t.Fatalf("a full or stale cluster can still be sold later: %v", err)
	}
}

func TestBundleCheckIsOffWithoutReports(t *testing.T) {
	f := factsOf(false, false, nil, nil, nil, pool(1, "A", 8, 0), pool(2, "B", 8, 0))
	// only the GPU is constrained: nothing to disagree with
	if err := checkDeliverable(orderItems(4), f); err != nil {
		t.Fatalf("legacy mode: %v", err)
	}
}
