// Package invsim is the inventory report simulator (collector stage A).
//
// It pretends to be the in-cluster collector: it reads a YAML description of a
// cluster and pushes a freshly built report to the compute resource process
// (POST /v1/inventory) every few seconds. It talks to nothing else.
package invsim

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"token_system/internal/inventory"
)

const (
	DefaultInterval = 15 * time.Second
	DefaultURL      = "http://127.0.0.1:8084/v1/inventory"

	OmitStorage = "storage"
	OmitNetwork = "network"
	OmitGPUs    = "gpus"
)

// Config describes one simulated cluster.
type Config struct {
	ClusterRef string        `yaml:"cluster_ref"`
	URL        string        `yaml:"url"`
	Interval   time.Duration `yaml:"interval"`
	GPUs       []GPUNode     `yaml:"gpus"`
	Storage    []Storage     `yaml:"storage"`
	Network    []Network     `yaml:"network"`
}

// GPUNode is one node with Count whole cards of one model. Cards are numbered
// 0..Count-1; the first Allocated are allocated, then Unhealthy, then Draining
// ones, the rest are idle. Device UUIDs are derived from cluster, node and
// index so they stay the same across restarts.
type GPUNode struct {
	Node      string `yaml:"node"`
	Model     string `yaml:"model"`
	MemoryGB  int    `yaml:"memory_gb"`
	Count     int    `yaml:"count"`
	Allocated int    `yaml:"allocated"`
	Unhealthy int    `yaml:"unhealthy"`
	Draining  int    `yaml:"draining"`
}

type Storage struct {
	StorageClass    string `yaml:"storage_class"`
	Protocol        string `yaml:"protocol"`
	Fabric          string `yaml:"fabric"`
	NetworkID       string `yaml:"network_id"`
	Endpoint        string `yaml:"endpoint"`
	CapacityTotalGB int    `yaml:"capacity_total_gb"`
	CapacityFreeGB  int    `yaml:"capacity_free_gb"`
	ThroughputMbps  int    `yaml:"throughput_mbps"`
	Replication     int    `yaml:"replication"`
	Encrypted       bool   `yaml:"encrypted"`
	// Reachable defaults to true; set it to false to simulate a storage
	// system the collector can see but cannot attach.
	Reachable *bool `yaml:"reachable"`
	// Accounting is "observed" (default; empty leaves what the platform has) or
	// "quota"; OvercommitRatio is the quota multiplier (default 1.0). Both are
	// only used when the platform runs with INVENTORY_SOURCE=report.
	Accounting      string  `yaml:"accounting"`
	OvercommitRatio float64 `yaml:"overcommit_ratio"`
}

type Network struct {
	Fabric        string `yaml:"fabric"`
	NetworkID     string `yaml:"network_id"`
	BandwidthMbps int    `yaml:"bandwidth_mbps"`
	// Healthy defaults to true.
	Healthy *bool `yaml:"healthy"`
	// Accounting / OvercommitRatio: see Storage.
	Accounting      string  `yaml:"accounting"`
	OvercommitRatio float64 `yaml:"overcommit_ratio"`
}

// Parse reads and validates a YAML config. Unknown keys are errors so a typo
// does not silently turn a field off.
func Parse(data []byte) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}
	c.normalize()
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// Load is Parse on a file.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	return Parse(data)
}

func (c *Config) normalize() {
	c.ClusterRef = strings.TrimSpace(c.ClusterRef)
	c.URL = strings.TrimSpace(c.URL)
	if c.URL == "" {
		c.URL = DefaultURL
	}
	if c.Interval == 0 {
		c.Interval = DefaultInterval
	}
	for i := range c.Storage {
		s := &c.Storage[i]
		s.StorageClass = strings.TrimSpace(s.StorageClass)
		s.Protocol = strings.TrimSpace(s.Protocol)
		s.Fabric = strings.TrimSpace(s.Fabric)
		s.NetworkID = strings.TrimSpace(s.NetworkID)
		if s.Replication <= 0 {
			s.Replication = 1
		}
	}
	for i := range c.Network {
		n := &c.Network[i]
		n.Fabric = strings.TrimSpace(n.Fabric)
		n.NetworkID = strings.TrimSpace(n.NetworkID)
	}
	for i := range c.GPUs {
		g := &c.GPUs[i]
		g.Node = strings.TrimSpace(g.Node)
		g.Model = strings.TrimSpace(g.Model)
	}
}

// Validate rejects configs the real collector would never produce.
func (c Config) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.ClusterRef == "" {
		bad("cluster_ref is required")
	}
	if c.Interval < time.Second {
		bad("interval must be at least 1s, got %s", c.Interval)
	}
	if c.Interval >= inventory.DefaultMaxAge {
		bad("interval %s is not shorter than the %s freshness window, data would always look stale", c.Interval, inventory.DefaultMaxAge)
	}
	if len(c.GPUs)+len(c.Storage)+len(c.Network) == 0 {
		bad("nothing to report: add at least one of gpus, storage, network")
	}

	nodes := map[string]bool{}
	for i, g := range c.GPUs {
		at := fmt.Sprintf("gpus[%d]", i)
		if g.Node == "" || g.Model == "" {
			bad("%s: node and model are required", at)
		}
		if nodes[g.Node] {
			bad("%s: node %q is listed twice", at, g.Node)
		}
		nodes[g.Node] = true
		if g.Count <= 0 {
			bad("%s: count must be positive", at)
		}
		if g.MemoryGB < 0 {
			bad("%s: memory_gb must not be negative", at)
		}
		if g.Allocated < 0 || g.Unhealthy < 0 || g.Draining < 0 || g.Allocated+g.Unhealthy+g.Draining > g.Count {
			bad("%s: allocated+unhealthy+draining must be between 0 and count (%d)", at, g.Count)
		}
	}

	seenStorage := map[string]bool{}
	for i, s := range c.Storage {
		at := fmt.Sprintf("storage[%d]", i)
		if s.StorageClass == "" || s.Protocol == "" {
			bad("%s: storage_class and protocol are required", at)
		}
		key := strings.ToLower(s.StorageClass + "\x00" + s.Protocol)
		if seenStorage[key] {
			bad("%s: storage_class %q with protocol %q is listed twice", at, s.StorageClass, s.Protocol)
		}
		seenStorage[key] = true
		if s.CapacityTotalGB <= 0 {
			bad("%s: capacity_total_gb must be positive", at)
		}
		if s.CapacityFreeGB < 0 || s.CapacityFreeGB > s.CapacityTotalGB {
			bad("%s: capacity_free_gb must be between 0 and capacity_total_gb", at)
		}
		if s.ThroughputMbps < 0 {
			bad("%s: throughput_mbps must not be negative", at)
		}
		if _, err := inventory.ValidateAccounting(s.Accounting, s.OvercommitRatio); err != nil {
			bad("%s: %v", at, err)
		}
	}

	seenNetwork := map[string]bool{}
	for i, n := range c.Network {
		at := fmt.Sprintf("network[%d]", i)
		if n.Fabric == "" && n.NetworkID == "" {
			bad("%s: fabric or network_id is required", at)
		}
		key := n.Fabric + "\x00" + n.NetworkID
		if seenNetwork[key] {
			bad("%s: fabric %q network_id %q is listed twice", at, n.Fabric, n.NetworkID)
		}
		seenNetwork[key] = true
		if n.BandwidthMbps <= 0 {
			bad("%s: bandwidth_mbps must be positive", at)
		}
		if _, err := inventory.ValidateAccounting(n.Accounting, n.OvercommitRatio); err != nil {
			bad("%s: %v", at, err)
		}
	}
	return errors.Join(errs...)
}

// Omit is the set of report classes to leave out (sent as null).
type Omit map[string]bool

// ParseOmit parses the --omit flag value: comma separated storage, network, gpus.
func ParseOmit(v string) (Omit, error) {
	out := Omit{}
	for _, part := range strings.Split(v, ",") {
		part = strings.ToLower(strings.TrimSpace(part))
		switch part {
		case "":
		case OmitStorage, OmitNetwork, OmitGPUs:
			out[part] = true
		case "gpu":
			out[OmitGPUs] = true
		default:
			return nil, fmt.Errorf("unknown --omit value %q (use storage, network or gpus)", part)
		}
	}
	return out, nil
}
