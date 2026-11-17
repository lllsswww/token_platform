package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"token_system/internal/compute"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type ComputeAlloc interface {
	Allocate(ctx context.Context, model string, hints compute.Hints) (id string, spec json.RawMessage, err error)
	Release(ctx context.Context, instanceID string) error
}

type StorageProvider interface {
	Provision(ctx context.Context, tenantID int64, sku SKU, spec Spec) (instanceID string, out json.RawMessage, err error)
	Release(ctx context.Context, instanceID string) error
}

type NetworkProvider interface {
	Provision(ctx context.Context, tenantID int64, sku SKU, spec Spec) (instanceID string, out json.RawMessage, err error)
	Release(ctx context.Context, instanceID string) error
}

type OrderSource interface {
	CompleteOrder(ctx context.Context, orderNo string) error
}

type MeterCharger interface {
	DirectCharge(ctx context.Context, in DirectChargeReq) error
}

type CreditGranter interface {
	GrantWallet(ctx context.Context, in GrantWalletReq) error
}

type GrantWalletReq struct {
	TenantID  int64
	Kind      string
	BundleID  int64
	OrderNo   string
	Remaining decimal.Decimal
	Currency  string
	ExpireAt  time.Time
}

type DirectChargeReq struct {
	TenantID     int64
	RequestID    string
	SKUCode      string
	Kind         string
	Amount       decimal.Decimal
	PriceVersion int
	Strict       bool
	CashOnly     bool
}

type ComputeClientAlloc struct {
	Client *compute.Client
}

func (a ComputeClientAlloc) Allocate(ctx context.Context, model string, hints compute.Hints) (string, json.RawMessage, error) {
	if a.Client == nil {
		return "", nil, fmt.Errorf("compute client not configured")
	}
	inst, err := a.Client.Allocate(ctx, model, hints)
	if err != nil {
		return "", nil, err
	}
	spec, _ := json.Marshal(map[string]any{
		"pool_id":   inst.PoolID,
		"gpu_type":  inst.GPUType,
		"gpu_count": inst.GPUCount,
		"model":     inst.Model,
		"node_name": inst.NodeName,
	})
	return inst.InstanceID, spec, nil
}

func (a ComputeClientAlloc) Release(ctx context.Context, instanceID string) error {
	if a.Client == nil {
		return fmt.Errorf("compute client not configured")
	}
	_, err := a.Client.Release(ctx, instanceID)
	return err
}

type FakeStorage struct{}

func (FakeStorage) Provision(_ context.Context, tenantID int64, sku SKU, spec Spec) (string, json.RawMessage, error) {
	id := "st-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	out, _ := json.Marshal(map[string]any{
		"provider":      "fake",
		"tenant_id":     tenantID,
		"sku_code":      sku.SKUCode,
		"capacity_gb":   spec.CapacityGB,
		"object_prefix": fmt.Sprintf("tenants/%d/%s/", tenantID, sku.SKUCode),
	})
	return id, out, nil
}

func (FakeStorage) Release(_ context.Context, _ string) error { return nil }

type FakeNetwork struct{}

func (FakeNetwork) Provision(_ context.Context, tenantID int64, sku SKU, spec Spec) (string, json.RawMessage, error) {
	id := "net-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	out, _ := json.Marshal(map[string]any{
		"provider":       "fake",
		"tenant_id":      tenantID,
		"sku_code":       sku.SKUCode,
		"bandwidth_mbps": spec.BandwidthMbps,
		"vpc_ref":        fmt.Sprintf("fake-vpc-%d", tenantID),
	})
	return id, out, nil
}

func (FakeNetwork) Release(_ context.Context, _ string) error { return nil }

type ChargeFunc func(context.Context, DirectChargeReq) error

func (f ChargeFunc) DirectCharge(ctx context.Context, in DirectChargeReq) error {
	if f == nil {
		return nil
	}
	return f(ctx, in)
}

type CompleteFunc func(context.Context, string) error

func (f CompleteFunc) CompleteOrder(ctx context.Context, orderNo string) error {
	if f == nil {
		return nil
	}
	return f(ctx, orderNo)
}

type GrantFunc func(context.Context, GrantWalletReq) error

func (f GrantFunc) GrantWallet(ctx context.Context, in GrantWalletReq) error {
	if f == nil {
		return nil
	}
	return f(ctx, in)
}
