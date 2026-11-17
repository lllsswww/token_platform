package invsim

import (
	"fmt"

	"github.com/google/uuid"

	"token_system/internal/inventory"
)

// Payload is the wire form of one report. It deliberately has no observed_at
// (neither on the report nor on any row): the receiver stamps its own clock, so
// simulator clock drift cannot shrink the freshness window.
//
// A class that is nil is sent as JSON null, which the receiver treats as "not
// collected this round" and leaves untouched. An empty non-nil slice would mean
// "this class now has nothing" and would mark every existing target as gone, so
// Build never produces one.
type Payload struct {
	ClusterRef string       `json:"cluster_ref"`
	Storage    []StorageRow `json:"storage"`
	Network    []NetworkRow `json:"network"`
	GPUs       []GPURow     `json:"gpus"`
}

type StorageRow struct {
	StorageClass    string `json:"storage_class"`
	Protocol        string `json:"protocol"`
	Fabric          string `json:"fabric"`
	NetworkID       string `json:"network_id"`
	Endpoint        string `json:"endpoint"`
	CapacityTotalGB int    `json:"capacity_total_gb"`
	CapacityFreeGB  int    `json:"capacity_free_gb"`
	ThroughputMbps  int    `json:"throughput_mbps"`
	Replication     int    `json:"replication"`
	Encrypted       bool   `json:"encrypted"`
	Reachable       bool   `json:"reachable"`
	// Left out of the report when empty, so the platform keeps its setting.
	Accounting      string  `json:"accounting,omitempty"`
	OvercommitRatio float64 `json:"overcommit_ratio,omitempty"`
}

type NetworkRow struct {
	Fabric        string `json:"fabric"`
	NetworkID     string `json:"network_id"`
	BandwidthMbps int    `json:"bandwidth_mbps"`
	Healthy       bool   `json:"healthy"`

	Accounting      string  `json:"accounting,omitempty"`
	OvercommitRatio float64 `json:"overcommit_ratio,omitempty"`
}

type GPURow struct {
	NodeName   string `json:"node_name"`
	UUID       string `json:"device_uuid"`
	Model      string `json:"model"`
	MemoryGB   int    `json:"memory_gb"`
	Status     string `json:"status"`
	MIGProfile string `json:"mig_profile"`
}

// gpuNamespace makes simulated device UUIDs deterministic.
var gpuNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("token_system/invsim/gpu"))

// DeviceUUID is the stable simulated UUID of card idx on node.
func DeviceUUID(cluster, node string, idx int) string {
	return "GPU-" + uuid.NewSHA1(gpuNamespace, []byte(fmt.Sprintf("%s/%s/%d", cluster, node, idx))).String()
}

// Build constructs a brand new report from the config. Every call allocates new
// slices; nothing is cached or shared between rounds.
func Build(c Config, omit Omit) Payload {
	p := Payload{ClusterRef: c.ClusterRef}
	if !omit[OmitGPUs] && len(c.GPUs) > 0 {
		p.GPUs = make([]GPURow, 0, totalCards(c.GPUs))
		for _, n := range c.GPUs {
			for i := 0; i < n.Count; i++ {
				p.GPUs = append(p.GPUs, GPURow{
					NodeName: n.Node,
					UUID:     DeviceUUID(c.ClusterRef, n.Node, i),
					Model:    n.Model,
					MemoryGB: n.MemoryGB,
					Status:   cardStatus(n, i),
				})
			}
		}
	}
	if !omit[OmitStorage] && len(c.Storage) > 0 {
		p.Storage = make([]StorageRow, 0, len(c.Storage))
		for _, s := range c.Storage {
			p.Storage = append(p.Storage, StorageRow{
				StorageClass:    s.StorageClass,
				Protocol:        s.Protocol,
				Fabric:          s.Fabric,
				NetworkID:       s.NetworkID,
				Endpoint:        s.Endpoint,
				CapacityTotalGB: s.CapacityTotalGB,
				CapacityFreeGB:  s.CapacityFreeGB,
				ThroughputMbps:  s.ThroughputMbps,
				Replication:     s.Replication,
				Encrypted:       s.Encrypted,
				Reachable:       boolOr(s.Reachable, true),
				Accounting:      s.Accounting,
				OvercommitRatio: s.OvercommitRatio,
			})
		}
	}
	if !omit[OmitNetwork] && len(c.Network) > 0 {
		p.Network = make([]NetworkRow, 0, len(c.Network))
		for _, n := range c.Network {
			p.Network = append(p.Network, NetworkRow{
				Fabric:        n.Fabric,
				NetworkID:     n.NetworkID,
				BandwidthMbps: n.BandwidthMbps,
				Healthy:       boolOr(n.Healthy, true),

				Accounting:      n.Accounting,
				OvercommitRatio: n.OvercommitRatio,
			})
		}
	}
	return p
}

func totalCards(nodes []GPUNode) int {
	n := 0
	for _, g := range nodes {
		n += g.Count
	}
	return n
}

func cardStatus(n GPUNode, idx int) string {
	switch {
	case idx < n.Allocated:
		return inventory.GPUAllocated
	case idx < n.Allocated+n.Unhealthy:
		return inventory.GPUUnhealthy
	case idx < n.Allocated+n.Unhealthy+n.Draining:
		return inventory.GPUDraining
	default:
		return inventory.GPUIdle
	}
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}
