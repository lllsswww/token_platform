package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"token_system/internal/inventory"

	"github.com/google/uuid"
)

// ObservedStorage provisions a slice of a reported storage target.
// The instance spec records the endpoint, fabric and remaining identity of that target.
type ObservedStorage struct {
	Book inventory.Book
}

// ObservedNetwork provisions a bandwidth slice on a reported fabric.
type ObservedNetwork struct {
	Book inventory.Book
}

func (p ObservedStorage) Provision(ctx context.Context, tenantID int64, sku SKU, spec Spec) (string, json.RawMessage, error) {
	if p.Book == nil {
		return "", nil, ErrInventory
	}
	need := spec.CapacityGB
	if need <= 0 {
		need = 1
	}
	id := "st-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	cluster := strings.TrimSpace(spec.ClusterRef)
	if cluster == "" {
		cluster = inventory.ClusterFrom(ctx)
	}
	target, err := p.Book.ReserveStorage(ctx, inventory.Query{
		Holder:       id,
		ClusterRef:   cluster,
		StorageClass: spec.StorageClass,
		Fabric:       spec.Fabric,
		NetworkID:    spec.NetworkID,
		Need:         need,
	})
	if err != nil {
		return "", nil, observedErr(err)
	}
	out, _ := json.Marshal(map[string]any{
		"provider":        "observed",
		"tenant_id":       tenantID,
		"sku_code":        sku.SKUCode,
		"capacity_gb":     need,
		"cluster_ref":     target.ClusterRef,
		"storage_class":   target.StorageClass,
		"protocol":        target.Protocol,
		"fabric":          target.Fabric,
		"network_id":      target.NetworkID,
		"endpoint":        target.Endpoint,
		"throughput_mbps": target.ThroughputMbps,
		"encrypted":       target.Encrypted,
		"target_id":       target.ID,
	})
	return id, out, nil
}

func (p ObservedStorage) Release(ctx context.Context, instanceID string) error {
	if p.Book == nil {
		return ErrInventory
	}
	return p.Book.Release(ctx, strings.TrimSpace(instanceID))
}

func (p ObservedNetwork) Provision(ctx context.Context, tenantID int64, sku SKU, spec Spec) (string, json.RawMessage, error) {
	if p.Book == nil {
		return "", nil, ErrInventory
	}
	need := spec.BandwidthMbps
	if need <= 0 {
		need = 1
	}
	id := "net-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	cluster := strings.TrimSpace(spec.ClusterRef)
	if cluster == "" {
		cluster = inventory.ClusterFrom(ctx)
	}
	target, err := p.Book.ReserveNetwork(ctx, inventory.Query{
		Holder:     id,
		ClusterRef: cluster,
		Fabric:     spec.Fabric,
		NetworkID:  spec.NetworkID,
		Need:       need,
	})
	if err != nil {
		return "", nil, observedErr(err)
	}
	out, _ := json.Marshal(map[string]any{
		"provider":       "observed",
		"tenant_id":      tenantID,
		"sku_code":       sku.SKUCode,
		"bandwidth_mbps": need,
		"cluster_ref":    target.ClusterRef,
		"fabric":         target.Fabric,
		"network_id":     target.NetworkID,
		"target_id":      target.ID,
	})
	return id, out, nil
}

func (p ObservedNetwork) Release(ctx context.Context, instanceID string) error {
	if p.Book == nil {
		return ErrInventory
	}
	return p.Book.Release(ctx, strings.TrimSpace(instanceID))
}

func observedErr(err error) error {
	if errors.Is(err, inventory.ErrNoCapacity) || errors.Is(err, inventory.ErrEmptyCluster) || errors.Is(err, inventory.ErrStale) {
		return fmt.Errorf("%w: %v", ErrInventory, err)
	}
	return err
}
