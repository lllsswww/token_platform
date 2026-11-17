package inventory

import (
	"fmt"
	"math"
	"strings"
	"time"
)

func Sellable(free, reserved, watermark int) int {
	n := free - reserved - watermark
	if n < 0 {
		return 0
	}
	return n
}

func WatermarkOf(free, pct int) int {
	if pct <= 0 || free <= 0 {
		return 0
	}
	if pct > 100 {
		pct = 100
	}
	return free * pct / 100
}

// IsQuota reports whether an accounting mode string selects quota accounting.
// Anything else (including empty, from rows written before 1C) is observed.
func IsQuota(mode string) bool {
	return strings.EqualFold(strings.TrimSpace(mode), AccountingQuota)
}

// NormalizeAccounting maps free text to a stored mode. Empty stays empty so a
// report that does not mention it leaves the stored mode alone.
func NormalizeAccounting(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "":
		return "", nil
	case AccountingObserved:
		return AccountingObserved, nil
	case AccountingQuota:
		return AccountingQuota, nil
	default:
		return "", fmt.Errorf("%w: accounting must be observed or quota", ErrBadAccounting)
	}
}

// MaxOvercommitRatio bounds what a report may ask for; anything above is a typo.
const MaxOvercommitRatio = 10.0

// ValidateAccounting checks the accounting fields of one reported row.
// Zero ratio means "unset" and is accepted.
func ValidateAccounting(mode string, ratio float64) (string, error) {
	norm, err := NormalizeAccounting(mode)
	if err != nil {
		return "", err
	}
	if ratio < 0 || ratio > MaxOvercommitRatio || math.IsNaN(ratio) {
		return "", fmt.Errorf("%w: overcommit_ratio must be in (0, %g]", ErrBadAccounting, MaxOvercommitRatio)
	}
	return norm, nil
}

// RatioOf is the effective overcommit ratio: unset or non-positive is 1.0.
func RatioOf(r float64) float64 {
	if r <= 0 {
		return 1
	}
	return r
}

// QuotaCap is what a quota target may sell in total before any hold:
// total * overcommit * (1 - watermark). Rounded down, never negative.
func QuotaCap(total int, ratio float64, pct int) int {
	if total <= 0 {
		return 0
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	n := int(math.Floor(float64(total)*RatioOf(ratio)*float64(100-pct)/100 + 1e-9))
	if n < 0 {
		return 0
	}
	return n
}

// StorageWatermark is the watermark a storage target is held to. Observed mode
// keeps a share of what is free; quota mode keeps a share of the total.
func StorageWatermark(t StorageTarget, pct int) int {
	if IsQuota(t.Accounting) {
		return WatermarkOf(t.CapacityTotalGB, pct)
	}
	return WatermarkOf(t.CapacityFreeGB, pct)
}

// StorageSellable is what one reservation could still take from a storage
// target, in GB. It does not look at freshness or reachability; callers do.
//
// Observed: free - holds - watermark(free).
// Quota:    total*overcommit*(1-watermark) - holds, and nothing while the
// physical free space is already under the watermark of the total. Customers
// writing into their own slice lowers physical free but not the quota, so the
// written data is never subtracted twice.
func StorageSellable(t StorageTarget, reserved, pct int) int {
	if IsQuota(t.Accounting) {
		if t.CapacityFreeGB < WatermarkOf(t.CapacityTotalGB, pct) {
			return 0
		}
		n := QuotaCap(t.CapacityTotalGB, t.OvercommitRatio, pct) - reserved
		if n < 0 {
			return 0
		}
		return n
	}
	return Sellable(t.CapacityFreeGB, reserved, WatermarkOf(t.CapacityFreeGB, pct))
}

// NetworkWatermark is the watermark of a network target (a share of its bandwidth).
func NetworkWatermark(t NetworkTarget, pct int) int {
	return WatermarkOf(t.BandwidthMbps, pct)
}

// NetworkSellable is the bandwidth one reservation could still take, in Mbps.
// A fabric reports only its bandwidth, so there is no physical free to check;
// quota mode differs from observed mode by the overcommit ratio.
func NetworkSellable(t NetworkTarget, reserved, pct int) int {
	if IsQuota(t.Accounting) {
		n := QuotaCap(t.BandwidthMbps, t.OvercommitRatio, pct) - reserved
		if n < 0 {
			return 0
		}
		return n
	}
	return Sellable(t.BandwidthMbps, reserved, WatermarkOf(t.BandwidthMbps, pct))
}

func Fresh(observed, now time.Time, maxAge time.Duration) bool {
	if maxAge <= 0 || observed.IsZero() {
		return !observed.IsZero() || maxAge <= 0
	}
	if observed.IsZero() {
		return false
	}
	return !observed.Before(now.Add(-maxAge))
}

func NormalizeGPUStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case GPUIdle, "ready", "healthy":
		return GPUIdle
	case GPUAllocated, "used", "busy":
		return GPUAllocated
	case GPUDraining, "cordon", "drain":
		return GPUDraining
	default:
		return GPUUnhealthy
	}
}

func GPUCounts(devices []GPUDevice, cluster, model string, now time.Time, maxAge time.Duration) (healthy int, seen bool, fresh bool) {
	cluster = strings.TrimSpace(cluster)
	model = strings.TrimSpace(model)
	var newest time.Time
	for _, d := range devices {
		if cluster != "" && d.ClusterRef != cluster {
			continue
		}
		if model != "" && !strings.EqualFold(d.Model, model) {
			continue
		}
		seen = true
		if d.ObservedAt.After(newest) {
			newest = d.ObservedAt
		}
		switch NormalizeGPUStatus(d.Status) {
		case GPUIdle, GPUAllocated:
			healthy++
		}
	}
	if !seen {
		return 0, false, false
	}
	return healthy, true, Fresh(newest, now, maxAge)
}

func ChooseStorage(targets []StorageTarget, networks []NetworkTarget, holds []Hold, q Query) (StorageTarget, error) {
	if q.Need <= 0 {
		q.Need = 1
	}
	reserved := reservedBy(holds, KindStorage)
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	var best StorageTarget
	found := false
	for _, t := range targets {
		if !t.Reachable || !match(t.ClusterRef, q.ClusterRef) || !matchFold(t.StorageClass, q.StorageClass) || !matchFold(t.Fabric, q.Fabric) || !match(t.NetworkID, q.NetworkID) || !matchFold(t.Protocol, q.Protocol) {
			continue
		}
		if !Fresh(t.ObservedAt, now, q.MaxAge) || !storageAttached(t, networks, now, q.MaxAge) {
			continue
		}
		free := StorageSellable(t, reserved[t.ID], q.WatermarkPct)
		if free < q.Need {
			continue
		}
		if !found || free > StorageSellable(best, reserved[best.ID], q.WatermarkPct) {
			best = t
			found = true
		}
	}
	if !found {
		return StorageTarget{}, fmt.Errorf("%w: storage", ErrNoCapacity)
	}
	return best, nil
}

func ChooseNetwork(targets []NetworkTarget, holds []Hold, q Query) (NetworkTarget, error) {
	if q.Need <= 0 {
		q.Need = 1
	}
	reserved := reservedBy(holds, KindNetwork)
	now := q.Now
	if now.IsZero() {
		now = time.Now()
	}
	var best NetworkTarget
	found := false
	for _, t := range targets {
		if !t.Healthy || !match(t.ClusterRef, q.ClusterRef) || !matchFold(t.Fabric, q.Fabric) || !match(t.NetworkID, q.NetworkID) {
			continue
		}
		if !Fresh(t.ObservedAt, now, q.MaxAge) {
			continue
		}
		free := NetworkSellable(t, reserved[t.ID], q.WatermarkPct)
		if free < q.Need {
			continue
		}
		if !found || free > NetworkSellable(best, reserved[best.ID], q.WatermarkPct) {
			best = t
			found = true
		}
	}
	if !found {
		return NetworkTarget{}, fmt.Errorf("%w: network", ErrNoCapacity)
	}
	return best, nil
}

// MatchStorage reports whether a target satisfies the placement filters a SKU
// spec carries (an empty filter matches anything), the same rule ChooseStorage
// applies. It says nothing about freshness or free space.
func MatchStorage(t StorageTarget, cluster, class, fabric, networkID string) bool {
	return match(t.ClusterRef, cluster) && matchFold(t.StorageClass, class) && matchFold(t.Fabric, fabric) && match(t.NetworkID, networkID)
}

// MatchNetwork is MatchStorage for network targets.
func MatchNetwork(t NetworkTarget, cluster, fabric, networkID string) bool {
	return match(t.ClusterRef, cluster) && matchFold(t.Fabric, fabric) && match(t.NetworkID, networkID)
}

func storageAttached(t StorageTarget, networks []NetworkTarget, now time.Time, maxAge time.Duration) bool {
	if strings.TrimSpace(t.Fabric) == "" && strings.TrimSpace(t.NetworkID) == "" {
		return true
	}
	for _, n := range networks {
		if !n.Healthy || !match(n.ClusterRef, t.ClusterRef) || !matchFold(n.Fabric, t.Fabric) || !match(n.NetworkID, t.NetworkID) {
			continue
		}
		if Fresh(n.ObservedAt, now, maxAge) {
			return true
		}
	}
	return false
}

func reservedBy(holds []Hold, kind string) map[int64]int {
	out := map[int64]int{}
	for _, h := range holds {
		if h.Kind != kind {
			continue
		}
		out[h.TargetID] += h.Amount
	}
	return out
}

func match(got, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return true
	}
	return strings.TrimSpace(got) == want
}

func matchFold(got, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(got), want)
}
