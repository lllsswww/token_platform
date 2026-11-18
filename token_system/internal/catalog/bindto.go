package catalog

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// DefaultStorageRetain is how long detached storage stays after the GPU
// instance is released (decision §10.7, development default). SameLifecycle
// on BindToRequest keeps storage and GPU on one lifecycle instead.
const DefaultStorageRetain = 7 * 24 * time.Hour

// BindToRequest is an additional purchase anchored to an instance the tenant
// already has. The new order has to land on that instance's cluster.
type BindToRequest struct {
	OrderNo          string
	AnchorInstanceID string
	AnchorCluster    string
	AnchorTenantID   int64
	BuyerTenantID    int64
	// RequestedCluster is empty when the caller accepts the anchor cluster.
	// Any other cluster is refused; the platform does not move the binding.
	RequestedCluster string
	Now              time.Time
	// RetainFor is the storage grace after the GPU is released. Zero uses
	// DefaultStorageRetain. Ignored when SameLifecycle is set.
	RetainFor     time.Duration
	SameLifecycle bool
}

// PurchaseAnchor is the row stored for an additional purchase. Status is
// "active" until a later batch releases it. HasRetainUntil is false when
// storage shares the GPU's lifecycle.
type PurchaseAnchor struct {
	OrderNo            string
	AnchorInstanceID   string
	TenantID           int64
	ClusterRef         string
	Status             string
	StorageRetainUntil time.Time
	HasRetainUntil     bool
}

// PlanBindTo checks an additional purchase and returns the row to store.
// It does not read inventory: "the original cluster is out of stock" is a
// later check. This function only decides which cluster is allowed.
func PlanBindTo(in BindToRequest) (PurchaseAnchor, error) {
	orderNo, err := bindID(in.OrderNo, 64, "订单号")
	if err != nil {
		return PurchaseAnchor{}, err
	}
	anchorID, err := bindID(in.AnchorInstanceID, 64, "要追加的实例")
	if err != nil {
		return PurchaseAnchor{}, err
	}
	cluster := strings.TrimSpace(in.AnchorCluster)
	if cluster == "" || utf8.RuneCountInString(cluster) > 256 || strings.ContainsAny(cluster, " \t\r\n") {
		return PurchaseAnchor{}, fmt.Errorf("%w: 追加购买缺少原实例所在的集群", ErrInvalid)
	}
	if in.AnchorTenantID <= 0 || in.BuyerTenantID <= 0 || in.AnchorTenantID != in.BuyerTenantID {
		return PurchaseAnchor{}, fmt.Errorf("%w: 不能把资源追加到其他租户的实例", ErrInvalid)
	}
	if requested := strings.TrimSpace(in.RequestedCluster); requested != "" && !strings.EqualFold(requested, cluster) {
		return PurchaseAnchor{}, fmt.Errorf("%w: 追加购买只能落在原实例所在的集群", ErrInvalid)
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	out := PurchaseAnchor{
		OrderNo:          orderNo,
		AnchorInstanceID: anchorID,
		TenantID:         in.BuyerTenantID,
		ClusterRef:       cluster,
		Status:           "active",
	}
	if in.SameLifecycle {
		return out, nil
	}
	if in.RetainFor < 0 {
		return PurchaseAnchor{}, fmt.Errorf("%w: 存储保留时间不合法", ErrInvalid)
	}
	retain := in.RetainFor
	if retain == 0 {
		retain = DefaultStorageRetain
	}
	out.StorageRetainUntil = now.Add(retain)
	out.HasRetainUntil = true
	return out, nil
}

func bindID(v string, max int, label string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > max || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("%w: %s不能为空", ErrInvalid, label)
	}
	return v, nil
}
