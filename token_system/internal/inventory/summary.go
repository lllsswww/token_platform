package inventory

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Target states reported by Summary. Anything but StateOK means the row takes
// no part in allocation, which is why its sellable amount is zero.
const (
	StateOK          = "ok"
	StateStale       = "stale"       // observation older than MaxAge: not "sold out", but unknown
	StateUnreachable = "unreachable" // storage target the collector could not reach
	StateUnhealthy   = "unhealthy"   // network fabric reported unhealthy
	StateDetached    = "detached"    // storage whose fabric/network has no fresh healthy entry
)

// StorageSummary is one storage target with the numbers ChooseStorage uses.
// SellableGB is what one reservation could still take from this target now.
type StorageSummary struct {
	StorageTarget
	ReservedGB  int    `json:"reserved_gb"`
	WatermarkGB int    `json:"watermark_gb"`
	SellableGB  int    `json:"sellable_gb"`
	Attached    bool   `json:"attached"`
	Fresh       bool   `json:"fresh"`
	AgeSec      int    `json:"age_sec"`
	State       string `json:"state"`
}

// NetworkSummary is one network target with the numbers ChooseNetwork uses.
type NetworkSummary struct {
	NetworkTarget
	ReservedMbps  int    `json:"reserved_mbps"`
	WatermarkMbps int    `json:"watermark_mbps"`
	SellableMbps  int    `json:"sellable_mbps"`
	Fresh         bool   `json:"fresh"`
	AgeSec        int    `json:"age_sec"`
	State         string `json:"state"`
}

// GPUGroup counts the cards of one model on one node. Cards are sold whole, so
// Sellable is the idle count, and zero once the observation is stale.
type GPUGroup struct {
	ClusterRef string `json:"cluster_ref"`
	NodeName   string `json:"node_name"`
	Model      string `json:"model"`
	MemoryGB   int    `json:"memory_gb"`
	Total      int    `json:"total"`
	Idle       int    `json:"idle"`
	Allocated  int    `json:"allocated"`
	Unhealthy  int    `json:"unhealthy"`
	Draining   int    `json:"draining"`
	// Held is the cards the platform has already handed to its own instances
	// on this node. It is only filled with node-level accounting
	// (GPU_ALLOCATION=node); Sellable is then Idle - Held.
	Held       int       `json:"held"`
	Sellable   int       `json:"sellable"`
	ObservedAt time.Time `json:"observed_at"`
	Fresh      bool      `json:"fresh"`
	AgeSec     int       `json:"age_sec"`
}

type GPUSummary struct {
	Total     int        `json:"total"`
	Idle      int        `json:"idle"`
	Allocated int        `json:"allocated"`
	Unhealthy int        `json:"unhealthy"`
	Draining  int        `json:"draining"`
	Sellable  int        `json:"sellable"`
	Groups    []GPUGroup `json:"groups"`
}

// Summary is the read model behind the "resource inventory" page. It reuses the
// allocation formulas (Sellable, WatermarkOf, Fresh), so what the page shows is
// what a reservation would actually see.
type Summary struct {
	GeneratedAt  time.Time        `json:"generated_at"`
	MaxAgeSec    int              `json:"max_age_sec"`
	WatermarkPct int              `json:"watermark_pct"`
	Storage      []StorageSummary `json:"storage"`
	Network      []NetworkSummary `json:"network"`
	GPU          GPUSummary       `json:"gpu"`
}

// BuildSummary turns a raw snapshot and the open holds into the summary. maxAge
// <= 0 disables the freshness check, matching Fresh.
func BuildSummary(snap Snapshot, holds []Hold, now time.Time, maxAge time.Duration, watermarkPct int) Summary {
	out := Summary{
		GeneratedAt:  now,
		MaxAgeSec:    int(maxAge / time.Second),
		WatermarkPct: watermarkPct,
		Storage:      []StorageSummary{},
		Network:      []NetworkSummary{},
		GPU:          GPUSummary{Groups: []GPUGroup{}},
	}
	storageHeld := reservedBy(holds, KindStorage)
	networkHeld := reservedBy(holds, KindNetwork)

	for _, t := range snap.Storage {
		fresh := Fresh(t.ObservedAt, now, maxAge)
		attached := storageAttached(t, snap.Network, now, maxAge)
		row := StorageSummary{
			StorageTarget: t,
			ReservedGB:    storageHeld[t.ID],
			WatermarkGB:   StorageWatermark(t, watermarkPct),
			Attached:      attached,
			Fresh:         fresh,
			AgeSec:        ageSec(t.ObservedAt, now),
		}
		switch {
		case !fresh:
			row.State = StateStale
		case !t.Reachable:
			row.State = StateUnreachable
		case !attached:
			row.State = StateDetached
		default:
			row.State = StateOK
			row.SellableGB = StorageSellable(t, row.ReservedGB, watermarkPct)
		}
		out.Storage = append(out.Storage, row)
	}
	sort.SliceStable(out.Storage, func(i, j int) bool {
		a, b := out.Storage[i], out.Storage[j]
		return lessKey(a.ClusterRef, b.ClusterRef, a.StorageClass, b.StorageClass, a.Protocol, b.Protocol, a.NetworkID, b.NetworkID)
	})

	for _, t := range snap.Network {
		fresh := Fresh(t.ObservedAt, now, maxAge)
		row := NetworkSummary{
			NetworkTarget: t,
			ReservedMbps:  networkHeld[t.ID],
			WatermarkMbps: NetworkWatermark(t, watermarkPct),
			Fresh:         fresh,
			AgeSec:        ageSec(t.ObservedAt, now),
		}
		switch {
		case !fresh:
			row.State = StateStale
		case !t.Healthy:
			row.State = StateUnhealthy
		default:
			row.State = StateOK
			row.SellableMbps = NetworkSellable(t, row.ReservedMbps, watermarkPct)
		}
		out.Network = append(out.Network, row)
	}
	sort.SliceStable(out.Network, func(i, j int) bool {
		a, b := out.Network[i], out.Network[j]
		return lessKey(a.ClusterRef, b.ClusterRef, a.Fabric, b.Fabric, a.NetworkID, b.NetworkID)
	})

	out.GPU = summarizeGPUs(snap.GPUs, now, maxAge)
	return out
}

func summarizeGPUs(devices []GPUDevice, now time.Time, maxAge time.Duration) GPUSummary {
	type key struct{ cluster, node, model string }
	groups := map[key]*GPUGroup{}
	var order []key
	for _, d := range devices {
		k := key{strings.TrimSpace(d.ClusterRef), strings.TrimSpace(d.NodeName), strings.TrimSpace(d.Model)}
		g, ok := groups[k]
		if !ok {
			g = &GPUGroup{ClusterRef: k.cluster, NodeName: k.node, Model: k.model}
			groups[k] = g
			order = append(order, k)
		}
		g.Total++
		if d.MemoryGB > g.MemoryGB {
			g.MemoryGB = d.MemoryGB
		}
		if d.ObservedAt.After(g.ObservedAt) {
			g.ObservedAt = d.ObservedAt
		}
		switch NormalizeGPUStatus(d.Status) {
		case GPUIdle:
			g.Idle++
		case GPUAllocated:
			g.Allocated++
		case GPUDraining:
			g.Draining++
		default:
			g.Unhealthy++
		}
	}
	sum := GPUSummary{Groups: make([]GPUGroup, 0, len(order))}
	for _, k := range order {
		g := groups[k]
		g.Fresh = Fresh(g.ObservedAt, now, maxAge)
		g.AgeSec = ageSec(g.ObservedAt, now)
		if g.Fresh {
			g.Sellable = g.Idle
		}
		sum.Total += g.Total
		sum.Idle += g.Idle
		sum.Allocated += g.Allocated
		sum.Unhealthy += g.Unhealthy
		sum.Draining += g.Draining
		sum.Sellable += g.Sellable
		sum.Groups = append(sum.Groups, *g)
	}
	sort.SliceStable(sum.Groups, func(i, j int) bool {
		a, b := sum.Groups[i], sum.Groups[j]
		return lessKey(a.ClusterRef, b.ClusterRef, a.NodeName, b.NodeName, a.Model, b.Model)
	})
	return sum
}

// ageSec is the observation age in whole seconds, -1 when it was never observed.
func ageSec(observed, now time.Time) int {
	if observed.IsZero() {
		return -1
	}
	d := now.Sub(observed)
	if d < 0 {
		return 0
	}
	return int(d / time.Second)
}

// lessKey compares string pairs lexicographically: (a1,b1), (a2,b2), ...
func lessKey(pairs ...string) bool {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i] != pairs[i+1] {
			return pairs[i] < pairs[i+1]
		}
	}
	return false
}

// Summary reads the current snapshot and every open hold, then summarizes them
// with the watermark and MaxAge this DB allocates with.
func (d *DB) Summary(ctx context.Context) (Summary, error) {
	if d == nil || d.SQL == nil {
		return Summary{}, fmt.Errorf("inventory db is not configured")
	}
	snap, err := d.Snapshot(ctx)
	if err != nil {
		return Summary{}, err
	}
	var holds []Hold
	for _, kind := range []string{KindStorage, KindNetwork} {
		part, err := d.loadHolds(ctx, d.SQL, kind)
		if err != nil {
			return Summary{}, err
		}
		holds = append(holds, part...)
	}
	sum := BuildSummary(snap, holds, d.now(), d.maxAge(), d.pct())
	if d.NodeGPU {
		gpuHeld, err := d.GPUHolds(ctx)
		if err != nil {
			return Summary{}, err
		}
		ApplyGPUHolds(&sum, gpuHeld)
	}
	return sum, nil
}

// CoverageKey is the lookup key used by GPUCoverage: cluster and model, both
// compared without case, the way reconcilePools matches pools to cards.
func CoverageKey(cluster, model string) string {
	return strings.ToLower(strings.TrimSpace(cluster)) + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

// GPUCoverage maps CoverageKey(cluster, model) to the newest observation time of
// any card ever reported for it. A compute pool whose key is present has its
// capacity overwritten by every GPU report (see reconcilePools).
func (d *DB) GPUCoverage(ctx context.Context) (map[string]time.Time, error) {
	if d == nil || d.SQL == nil {
		return nil, fmt.Errorf("inventory db is not configured")
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT cluster_ref, model, MAX(observed_at) FROM cluster_gpu GROUP BY cluster_ref, model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var cluster, model string
		var at time.Time
		if err := rows.Scan(&cluster, &model, &at); err != nil {
			return nil, err
		}
		k := CoverageKey(cluster, model)
		if at.After(out[k]) {
			out[k] = at
		}
	}
	return out, rows.Err()
}
