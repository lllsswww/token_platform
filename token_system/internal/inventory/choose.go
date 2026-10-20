package inventory

import (
	"fmt"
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
		free := Sellable(t.CapacityFreeGB, reserved[t.ID], WatermarkOf(t.CapacityFreeGB, q.WatermarkPct))
		if free < q.Need {
			continue
		}
		if !found || free > Sellable(best.CapacityFreeGB, reserved[best.ID], WatermarkOf(best.CapacityFreeGB, q.WatermarkPct)) {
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
		free := Sellable(t.BandwidthMbps, reserved[t.ID], WatermarkOf(t.BandwidthMbps, q.WatermarkPct))
		if free < q.Need {
			continue
		}
		if !found || free > Sellable(best.BandwidthMbps, reserved[best.ID], WatermarkOf(best.BandwidthMbps, q.WatermarkPct)) {
			best = t
			found = true
		}
	}
	if !found {
		return NetworkTarget{}, fmt.Errorf("%w: network", ErrNoCapacity)
	}
	return best, nil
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
