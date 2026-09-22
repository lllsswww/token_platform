package catalog

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestBindOnSaleSpecRequiresLiveTargets(t *testing.T) {
	models := []string{"demo-gpu"}
	pools := []PoolTarget{{ID: 7, Name: "local-gpu", GPUType: "sim-A100", Capacity: 4, Available: 3}}

	if _, err := BindOnSaleSpec(TypeToken, json.RawMessage(`{}`), models, pools); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token without model: %v", err)
	}
	token, err := BindOnSaleSpec(TypeToken, json.RawMessage(`{"public_model":"demo-gpu","enforce_models":true,"note":"keep"}`), models, pools)
	if err != nil {
		t.Fatal(err)
	}
	spec := ParseSpec(token)
	if spec.PublicModel != "demo-gpu" || !spec.EnforceModels || len(spec.ModelNames()) != 1 {
		t.Fatalf("token spec = %+v", spec)
	}
	var extra map[string]any
	if err := json.Unmarshal(token, &extra); err != nil || extra["note"] != "keep" {
		t.Fatalf("unknown key dropped: %s", token)
	}

	if _, err := BindOnSaleSpec(TypeCompute, json.RawMessage(`{"model":"demo-gpu","gpu_count":1}`), models, pools); !errors.Is(err, ErrInvalid) {
		t.Fatalf("compute without pool: %v", err)
	}
	gpu, err := BindOnSaleSpec(TypeCompute, json.RawMessage(`{"pool_id":7,"gpu_count":2,"model":"demo-gpu","gpu_type":"H100"}`), models, pools)
	if err != nil {
		t.Fatal(err)
	}
	got := ParseSpec(gpu)
	if got.PoolID != 7 || got.GPUType != "sim-A100" || got.GPUCount != 2 || got.Model != "demo-gpu" {
		t.Fatalf("gpu spec = %+v", got)
	}
	if _, err := BindOnSaleSpec(TypeCompute, json.RawMessage(`{"pool_id":7,"gpu_count":8,"model":"demo-gpu"}`), models, pools); !errors.Is(err, ErrInvalid) {
		t.Fatalf("gpu over capacity: %v", err)
	}

	if _, err := BindOnSaleSpec(TypeStorage, json.RawMessage(`{"stock":10}`), models, pools); !errors.Is(err, ErrInvalid) {
		t.Fatalf("storage without capacity: %v", err)
	}
	storage, err := BindOnSaleSpec(TypeStorage, json.RawMessage(`{"capacity_gb":100,"stock":0}`), models, pools)
	if err != nil {
		t.Fatal(err)
	}
	if ParseSpec(storage).CapacityGB != 100 || ParseSpec(storage).Stock == nil || *ParseSpec(storage).Stock != 0 {
		t.Fatalf("storage spec = %s", storage)
	}

	if _, err := BindOnSaleSpec(TypeNetwork, json.RawMessage(`{"bandwidth_mbps":1000}`), models, pools); !errors.Is(err, ErrInvalid) {
		t.Fatalf("network without stock: %v", err)
	}
	network, err := BindOnSaleSpec(TypeNetwork, json.RawMessage(`{"bandwidth_mbps":1000,"stock":50}`), models, pools)
	if err != nil {
		t.Fatal(err)
	}
	if ParseSpec(network).BandwidthMbps != 1000 {
		t.Fatalf("network spec = %s", network)
	}
}
