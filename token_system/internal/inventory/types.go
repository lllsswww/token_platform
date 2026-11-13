package inventory

import (
	"context"
	"errors"
	"time"
)

const (
	KindStorage = "storage"
	KindNetwork = "network"

	GPUIdle       = "idle"
	GPUAllocated  = "allocated"
	GPUUnhealthy  = "unhealthy"
	GPUDraining   = "draining"

	DefaultWatermarkPct = 10
	DefaultMaxAge       = time.Minute
)

var (
	ErrEmptyCluster    = errors.New("cluster_ref is required")
	ErrEmptyDeviceUUID = errors.New("every gpus[] entry needs a device_uuid")
	ErrNoCapacity   = errors.New("no reachable inventory for this request")
	ErrStale        = errors.New("inventory observation is stale")
)

// Report is one collector pass for a single cluster.
// Storage capacity comes from the storage controller. Fabric, isolation and
// endpoint describe whether that capacity is attachable on the storage network.
type Report struct {
	ClusterRef string           `json:"cluster_ref"`
	ObservedAt time.Time        `json:"observed_at"`
	Storage    []StorageTarget  `json:"storage"`
	Network    []NetworkTarget  `json:"network"`
	GPUs       []GPUDevice      `json:"gpus"`
}

type StorageTarget struct {
	ID              int64     `json:"id"`
	ClusterRef      string    `json:"cluster_ref"`
	StorageClass    string    `json:"storage_class"`
	Protocol        string    `json:"protocol"`
	Fabric          string    `json:"fabric"`
	NetworkID       string    `json:"network_id"`
	Endpoint        string    `json:"endpoint"`
	CapacityTotalGB int       `json:"capacity_total_gb"`
	CapacityFreeGB  int       `json:"capacity_free_gb"`
	ThroughputMbps  int       `json:"throughput_mbps"`
	Replication     int       `json:"replication"`
	Encrypted       bool      `json:"encrypted"`
	Reachable       bool      `json:"reachable"`
	ObservedAt      time.Time `json:"observed_at"`
}

type NetworkTarget struct {
	ID            int64     `json:"id"`
	ClusterRef    string    `json:"cluster_ref"`
	Fabric        string    `json:"fabric"`
	NetworkID     string    `json:"network_id"`
	BandwidthMbps int       `json:"bandwidth_mbps"`
	Healthy       bool      `json:"healthy"`
	ObservedAt    time.Time `json:"observed_at"`
}

type GPUDevice struct {
	ID         int64     `json:"id"`
	ClusterRef string    `json:"cluster_ref"`
	NodeName   string    `json:"node_name"`
	UUID       string    `json:"device_uuid"`
	Model      string    `json:"model"`
	MemoryGB   int       `json:"memory_gb"`
	Status     string    `json:"status"`
	MIGProfile string    `json:"mig_profile"`
	ObservedAt time.Time `json:"observed_at"`
}

type Hold struct {
	Holder   string
	Kind     string
	TargetID int64
	Amount   int
}

type Query struct {
	ClusterRef   string
	StorageClass string
	Fabric       string
	NetworkID    string
	Protocol     string
	Need         int
	Holder       string
	Now          time.Time
	MaxAge       time.Duration
	WatermarkPct int
}

type Snapshot struct {
	Storage []StorageTarget `json:"storage"`
	Network []NetworkTarget `json:"network"`
	GPUs    []GPUDevice     `json:"gpus"`
}

// Book places slices of observed capacity. Holder is the resource instance id.
type Book interface {
	ReserveStorage(ctx context.Context, q Query) (StorageTarget, error)
	ReserveNetwork(ctx context.Context, q Query) (NetworkTarget, error)
	Release(ctx context.Context, holder string) error
	Snapshot(ctx context.Context) (Snapshot, error)
}
