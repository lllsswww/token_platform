package catalog

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPlanBindToStaysOnTheAnchorCluster(t *testing.T) {
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	got, err := PlanBindTo(BindToRequest{
		OrderNo: "ord-9", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 4, Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ClusterRef != "cluster-a" || got.Status != "active" || !got.HasRetainUntil {
		t.Fatalf("%+v", got)
	}
	if !got.StorageRetainUntil.Equal(now.Add(DefaultStorageRetain)) {
		t.Fatalf("retain = %s", got.StorageRetainUntil)
	}
	// A differently cased name is the same cluster; the stored spelling is the anchor's.
	folded, err := PlanBindTo(BindToRequest{
		OrderNo: "ord-9", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 4, RequestedCluster: "Cluster-A", Now: now,
	})
	if err != nil || folded.ClusterRef != "cluster-a" {
		t.Fatalf("fold: %+v %v", folded, err)
	}
	_, err = PlanBindTo(BindToRequest{
		OrderNo: "ord-9", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 4, RequestedCluster: "cluster-b", Now: now,
	})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "只能落在原实例所在的集群") {
		t.Fatalf("other cluster: %v", err)
	}
	if strings.Contains(err.Error(), "cluster-b") {
		t.Fatalf("error names the other cluster: %v", err)
	}
	_, err = PlanBindTo(BindToRequest{
		OrderNo: "ord-9", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 5, Now: now,
	})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "其他租户") {
		t.Fatalf("other tenant: %v", err)
	}
	same, err := PlanBindTo(BindToRequest{
		OrderNo: "ord-8", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 4, Now: now, SameLifecycle: true, RetainFor: time.Hour,
	})
	if err != nil || same.HasRetainUntil || !same.StorageRetainUntil.IsZero() {
		t.Fatalf("same lifecycle: %+v %v", same, err)
	}
	custom, err := PlanBindTo(BindToRequest{
		OrderNo: "ord-7", AnchorInstanceID: "gpu-1", AnchorCluster: "cluster-a",
		AnchorTenantID: 4, BuyerTenantID: 4, Now: now, RetainFor: 48 * time.Hour,
	})
	if err != nil || !custom.StorageRetainUntil.Equal(now.Add(48*time.Hour)) {
		t.Fatalf("custom retain: %+v %v", custom, err)
	}
}
