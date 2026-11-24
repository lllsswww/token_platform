package controlplane

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"
)

func TestSampleFromUsageComputeUsesSKUNotThePool(t *testing.T) {
	at := time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC)
	row := store.UsageRow{
		RequestID: "compute:ri-1:1",
		Model:     "demo-gpu",
		SKUCode:   "",
		CreatedAt: at,
		ExtraUsage: usage.ExtraWithCompute(usage.ComputeUsage{
			InstanceID: "ri-1",
			PoolID:     99,
			GPUType:    "secret-gpu",
			GPUCount:   2,
			GPUSeconds: 120,
			SampleFrom: at.Add(-time.Minute).Format(time.RFC3339Nano),
			SampleTo:   at.Format(time.RFC3339Nano),
		}),
	}
	got := sampleFromUsage(row, "gpu-a")
	if got.Usage != "120" || got.UsageUnit != "gpu_second" {
		t.Fatalf("usage %+v", got)
	}
	if got.CostSource != costSourceSKU || got.CostSourceRef != "gpu-a" {
		t.Fatalf("source %+v", got)
	}
	if got.SampleFrom == "" || got.SampleTo == "" || got.At == "" {
		t.Fatalf("times %+v", got)
	}
	raw, _ := json.Marshal(got)
	body := string(raw)
	for _, leak := range []string{"secret-gpu", "pool_id", "cost_amount", `"amount"`} {
		if strings.Contains(body, leak) {
			t.Fatalf("sample leaked %q: %s", leak, body)
		}
	}
}

func TestSampleFromUsageModelCall(t *testing.T) {
	row := store.UsageRow{
		RequestID:   "req-1",
		Model:       "llama",
		TotalTokens: 42,
		CreatedAt:   time.Date(2026, 11, 18, 3, 0, 0, 0, time.UTC),
	}
	got := sampleFromUsage(row, "gpu-a")
	if got.Usage != "42" || got.UsageUnit != "token" || got.CostSource != costSourceModel || got.CostSourceRef != "llama" {
		t.Fatalf("%+v", got)
	}
}

func TestSampleFromUsageQuantityWithoutTokensIsSKU(t *testing.T) {
	row := store.UsageRow{
		RequestID: "storage:ri-9:1",
		Model:     "disk",
		SKUCode:   "sto-1",
		CreatedAt: time.Date(2026, 11, 18, 4, 0, 0, 0, time.UTC),
		ExtraUsage: usage.MarshalExtra(usage.ExtraUsage{
			Quantity: floatPtr(1.5),
		}),
	}
	got := sampleFromUsage(row, "other")
	if got.Usage != "1.5" || got.UsageUnit != "quantity" || got.CostSource != costSourceSKU || got.CostSourceRef != "sto-1" {
		t.Fatalf("%+v", got)
	}
}

func TestSampleFromUsageBadExtraIsZeroTokens(t *testing.T) {
	row := store.UsageRow{
		RequestID:  "req-bad",
		ExtraUsage: json.RawMessage(`{"compute_usage":`),
		CreatedAt:  time.Date(2026, 11, 18, 5, 0, 0, 0, time.UTC),
	}
	got := sampleFromUsage(row, "gpu-a")
	if got.Usage != "0" || got.UsageUnit != "token" || got.CostSource != costSourceModel {
		t.Fatalf("%+v", got)
	}
}

func TestClampSamplePage(t *testing.T) {
	page, size := clampSamplePage(0, 0)
	if page != 1 || size != 20 {
		t.Fatalf("default %d %d", page, size)
	}
	page, size = clampSamplePage(2, 500)
	if page != 2 || size != 50 {
		t.Fatalf("cap %d %d", page, size)
	}
}

func floatPtr(v float64) *float64 { return &v }
