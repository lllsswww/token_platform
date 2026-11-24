package catalog

import (
	"strings"
	"testing"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/inventory"
)

func runningInstance(cluster string, tenant int64) Instance {
	return Instance{
		InstanceID: "gpu-1", TenantID: tenant, Status: InstRunning, ClusterRef: cluster,
		ResourceType: TypeCompute,
	}
}

func TestAdditionalPurchaseStaysOnTheAnchorAndNamesNoCluster(t *testing.T) {
	const east, west = "cluster-east", "cluster-west"
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	// West can sell the whole order. East has GPUs but no storage or network,
	// so an ordinary order would move to west.
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, west, 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, west, 1000)},
		[]inventory.GPUGroup{gpuGroup(east, "e1", 8, true), gpuGroup(west, "w1", 8, true)},
		pool(1, east, 8, 0), pool(2, west, 8, 0))
	if got, err := chooseCluster(orderItems(4), f, ""); err != nil || got != west {
		t.Fatalf("unpinned order cluster=%q err=%v, want %s", got, err, west)
	}

	_, err := decideBind(runningInstance(east, 4), BindToRequest{
		OrderNo: "ord-1", AnchorInstanceID: "gpu-1", BuyerTenantID: 4, Now: now,
	}, orderItems(4), f.Pools, &f)
	if !errorsIsAnchorShort(err) {
		t.Fatalf("short anchor: %v", err)
	}
	assertNoClusterName(t, err.Error(), east, west)
	status, code, msg := MapError(err)
	if status != 400 || code != httperr.CodeAnchorClusterShort || msg != "原集群资源不足" {
		t.Fatalf("mapped %d %s %q", status, code, msg)
	}
	assertNoClusterName(t, msg, east, west)

	// The same order on west, where the stock is, is accepted and recorded there.
	ok, err := decideBind(runningInstance(west, 4), BindToRequest{
		OrderNo: "ord-2", AnchorInstanceID: "gpu-1", BuyerTenantID: 4, Now: now,
	}, orderItems(4), f.Pools, &f)
	if err != nil || ok.ClusterRef != west || ok.AnchorInstanceID != "gpu-1" || ok.TenantID != 4 || ok.Status != "active" {
		t.Fatalf("accepted anchor: %+v %v", ok, err)
	}
}

func TestAdditionalPurchaseRejectsOtherTenantAndClusterWithoutNamingThem(t *testing.T) {
	const east, west = "cluster-east", "cluster-west"
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, east, 1000, reportNow), target(2, west, 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, east, 1000), netTarget(2, west, 1000)},
		[]inventory.GPUGroup{gpuGroup(east, "e1", 8, true), gpuGroup(west, "w1", 8, true)},
		pool(1, east, 8, 0), pool(2, west, 8, 0))
	in := BindToRequest{OrderNo: "ord-3", AnchorInstanceID: "gpu-1", BuyerTenantID: 9, Now: now}
	_, err := decideBind(runningInstance(east, 4), in, orderItems(4), f.Pools, &f)
	if err == nil || !strings.Contains(err.Error(), "其他租户") {
		t.Fatalf("other tenant: %v", err)
	}
	assertNoClusterName(t, err.Error(), east, west)

	in.BuyerTenantID = 4
	in.RequestedCluster = west
	_, err = decideBind(runningInstance(east, 4), in, orderItems(4), f.Pools, &f)
	if err == nil || !strings.Contains(err.Error(), "只能落在原实例所在的集群") {
		t.Fatalf("other cluster: %v", err)
	}
	assertNoClusterName(t, err.Error(), east, west)

	// A SKU pinned to the other cluster is the same refusal, even when the
	// caller did not send a cluster.
	items := orderItems(4)
	items[1].Spec.ClusterRef = west
	in.RequestedCluster = ""
	_, err = decideBind(runningInstance(east, 4), in, items, f.Pools, &f)
	if err == nil || !strings.Contains(err.Error(), "只能落在原实例所在的集群") {
		t.Fatalf("pinned sku: %v", err)
	}
	assertNoClusterName(t, err.Error(), east, west)
}

func TestAdditionalPurchaseWithoutPlacementStillRecordsTheAnchor(t *testing.T) {
	got, err := decideBind(runningInstance("cluster-east", 4), BindToRequest{
		OrderNo: "ord-4", AnchorInstanceID: "gpu-1", BuyerTenantID: 4,
	}, nil, nil, nil)
	if err != nil || got.ClusterRef != "cluster-east" || !got.HasRetainUntil {
		t.Fatalf("%+v %v", got, err)
	}
	_, err = decideBind(Instance{InstanceID: "gpu-1", TenantID: 4, Status: InstReleased, ClusterRef: "cluster-east"}, BindToRequest{
		OrderNo: "ord-5", AnchorInstanceID: "gpu-1", BuyerTenantID: 4,
	}, nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "不在运行中") || strings.Contains(err.Error(), "cluster-east") {
		t.Fatalf("released: %v", err)
	}
}

func TestPinAnchorClusterDoesNotMoveTheOrder(t *testing.T) {
	got, err := pinAnchorCluster("cluster-west", "", false)
	if err != nil || got != "cluster-west" {
		t.Fatalf("ordinary: %q %v", got, err)
	}
	got, err = pinAnchorCluster("", "cluster-east", true)
	if err != nil || got != "cluster-east" {
		t.Fatalf("anchored: %q %v", got, err)
	}
	_, err = pinAnchorCluster("cluster-west", "cluster-east", true)
	if err == nil || strings.Contains(err.Error(), "cluster-east") || strings.Contains(err.Error(), "cluster-west") {
		t.Fatalf("conflict: %v", err)
	}
}

func errorsIsAnchorShort(err error) bool {
	return err != nil && strings.Contains(err.Error(), "原集群资源不足")
}

func assertNoClusterName(t *testing.T, msg, east, west string) {
	t.Helper()
	if strings.Contains(msg, east) || strings.Contains(msg, west) {
		t.Fatalf("error names a cluster: %q", msg)
	}
}
