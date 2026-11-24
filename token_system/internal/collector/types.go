package collector

// Card is one physical GPU from DCGM. MIG slices are not cards.
type Card struct {
	UUID      string
	ModelName string
	Hostname  string
	// MemoryMiB is the DCGM_FI_DEV_FB_TOTAL reading (mebibytes, or bytes when huge).
	MemoryMiB float64
	// XID is the last DCGM XID. 0 means none. Any other value, including a
	// sticky historical XID, marks the card unhealthy.
	XID int64
	// UtilKnown is false only when the utilization query itself failed.
	// A successful query that simply has no series for this card is Util 0.
	UtilKnown bool
	Util      float64
}

// Node is the slice of a Kubernetes Node the status mapping reads.
type Node struct {
	Name     string
	Hostname string // label kubernetes.io/hostname
	Ready    bool
	// Unschedulable is spec.unschedulable or the unschedulable taint (cordon or drain).
	Unschedulable bool
}

// Pod is one scheduled pod that asks for whole GPUs.
type Pod struct {
	Name     string
	NodeName string
	Phase    string
	GPUs     int
}

// GPU is one element of the inventory gpus[] array. MIGProfile is always empty:
// this collector does not report MIG.
type GPU struct {
	NodeName   string `json:"node_name"`
	UUID       string `json:"device_uuid"`
	Model      string `json:"model"`
	MemoryGB   int    `json:"memory_gb"`
	Status     string `json:"status"`
	MIGProfile string `json:"mig_profile"`
}

// Storage is one element of storage[]. The platform sells one VAST target per
// cluster (storage class + protocol), not one row per directory quota.
// Accounting is quota so a new row does not stay on the schema default
// "observed". OvercommitRatio is left unset so a ratio already stored is kept.
type Storage struct {
	StorageClass    string  `json:"storage_class"`
	Protocol        string  `json:"protocol"`
	Fabric          string  `json:"fabric"`
	NetworkID       string  `json:"network_id"`
	Endpoint        string  `json:"endpoint"`
	CapacityTotalGB int     `json:"capacity_total_gb"`
	CapacityFreeGB  int     `json:"capacity_free_gb"`
	ThroughputMbps  int     `json:"throughput_mbps"`
	Replication     int     `json:"replication"`
	Encrypted       bool    `json:"encrypted"`
	Reachable       bool    `json:"reachable"`
	Accounting      string  `json:"accounting,omitempty"`
	OvercommitRatio float64 `json:"overcommit_ratio,omitempty"`
}

// Network is the one fabric target in network[]. BandwidthMbps is the sum of
// host-port link capacities, not the live port rate. The rate is only proof
// that the telemetry sample had the counters. Accounting is quota; the ratio
// is left unset.
type Network struct {
	Fabric          string  `json:"fabric"`
	NetworkID       string  `json:"network_id"`
	BandwidthMbps   int     `json:"bandwidth_mbps"`
	Healthy         bool    `json:"healthy"`
	Accounting      string  `json:"accounting,omitempty"`
	OvercommitRatio float64 `json:"overcommit_ratio,omitempty"`
}

// Snapshot is the DCGM half of a round.
type Snapshot struct {
	Cards []Card
}
