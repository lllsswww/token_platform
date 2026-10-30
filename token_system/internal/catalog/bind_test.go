package catalog

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestValidateBindingRequiresMustBind(t *testing.T) {
	plan := []PlanItem{{SKUCode: "sku-gpu-a100", Quantity: decimal.NewFromInt(1)}}
	maps := []Mapping{{
		SourceCode:   "sku-gpu-a100",
		TargetCode:   "sku-net-1g",
		TargetName:   "内网 1Gbps",
		RelationType: RelMustBind,
		Enabled:      true,
		BindingRule:  "GPU 必须绑定网络",
	}}
	err := ValidateBinding(plan, maps)
	if !errors.Is(err, ErrBindingViolation) {
		t.Fatalf("got %v", err)
	}
	plan = append(plan, PlanItem{SKUCode: "sku-net-1g"})
	if err := ValidateBinding(plan, maps); err != nil {
		t.Fatal(err)
	}
}

func TestCheckoutUnitOnlyChargesSubscription(t *testing.T) {
	pub := DisplayPrice{HasPublished: true, UnitPrice: "10.00000000"}
	if !CheckoutUnit(BillMetered, pub).IsZero() {
		t.Fatal("metered checkout must be 0; usage is billed later")
	}
	got := CheckoutUnit(BillSubscription, pub)
	if !got.Equal(decimal.RequireFromString("10")) {
		t.Fatalf("got %s", got)
	}
}

func TestValidateBindingIgnoresDisabledAndContains(t *testing.T) {
	plan := []PlanItem{{SKUCode: "sku-gpu-a100"}}
	maps := []Mapping{
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-net-1g", RelationType: RelMustBind, Enabled: false},
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-storage-100g", RelationType: RelContains, Enabled: true},
	}
	if err := ValidateBinding(plan, maps); err != nil {
		t.Fatal(err)
	}
}

func TestExpandMustBindAddsMissingTargets(t *testing.T) {
	skus := []SKU{
		{ID: 1, SKUCode: "sku-gpu-a100", Name: "GPU", ResourceType: TypeCompute},
		{ID: 2, SKUCode: "sku-net-1g", Name: "Net", ResourceType: TypeNetwork},
		{ID: 3, SKUCode: "sku-storage-100g", Name: "Disk", ResourceType: TypeStorage},
	}
	maps := []Mapping{
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-net-1g", TargetSKUID: 2, RelationType: RelMustBind, Enabled: true},
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-storage-100g", TargetSKUID: 3, RelationType: RelMustBind, Enabled: true},
	}
	out := ExpandMustBind([]PlanItem{{SKUID: 1, SKUCode: "sku-gpu-a100", Quantity: decimal.NewFromInt(1)}}, skus, maps)
	if err := ValidateBinding(out, maps); err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatalf("len=%d", len(out))
	}
	auto := 0
	for _, it := range out {
		if it.AutoBound {
			auto++
		}
	}
	if auto != 2 {
		t.Fatalf("auto=%d", auto)
	}
	wide := ExpandMustBind([]PlanItem{{SKUID: 1, SKUCode: "sku-gpu-a100", Quantity: decimal.NewFromInt(3)}}, skus, maps)
	for _, it := range wide {
		if !it.Quantity.Equal(decimal.NewFromInt(3)) {
			t.Fatalf("%s qty=%s", it.SKUCode, it.Quantity)
		}
	}
}

func TestComposeReplacesMustBindTarget(t *testing.T) {
	skus := []SKU{
		{ID: 1, SKUCode: "sku-gpu-a100", Name: "GPU", ResourceType: TypeCompute},
		{ID: 2, SKUCode: "sku-net-1g", Name: "Net", ResourceType: TypeNetwork},
		{ID: 3, SKUCode: "sku-storage-100g", Name: "Disk", ResourceType: TypeStorage},
		{ID: 4, SKUCode: "sku-storage-500g", Name: "Disk 500", ResourceType: TypeStorage},
		{ID: 5, SKUCode: "sku-token-chat", Name: "Token", ResourceType: TypeToken},
	}
	maps := []Mapping{
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-net-1g", TargetSKUID: 2, RelationType: RelMustBind, Enabled: true},
		{SourceCode: "sku-gpu-a100", TargetCode: "sku-storage-100g", TargetSKUID: 3, RelationType: RelMustBind, Enabled: true},
	}
	one := decimal.NewFromInt(1)
	out, err := ShapePlan([]PlanItem{
		{SKUID: 1, SKUCode: "sku-gpu-a100", ResourceType: TypeCompute, Quantity: one},
		{SKUID: 4, SKUCode: "sku-storage-500g", ResourceType: TypeStorage, Quantity: one},
		{SKUID: 2, SKUCode: "sku-net-1g", ResourceType: TypeNetwork, Quantity: one},
	}, skus, maps, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 {
		t.Fatalf("compose len=%d", len(out))
	}
	for _, it := range out {
		if it.SKUCode == "sku-storage-100g" || it.AutoBound {
			t.Fatalf("compose appended mapped sku: %+v", it)
		}
	}
	plain, err := ShapePlan([]PlanItem{{SKUID: 1, SKUCode: "sku-gpu-a100", ResourceType: TypeCompute, Quantity: one}}, skus, maps, false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range plain {
		if it.SKUCode == "sku-storage-100g" && it.AutoBound {
			found = true
		}
	}
	if !found || len(plain) != 3 {
		t.Fatalf("plain plan=%v", plain)
	}
	if _, err := ShapePlan([]PlanItem{
		{SKUCode: "sku-gpu-a100", ResourceType: TypeCompute, Quantity: one},
		{SKUCode: "sku-storage-100g", ResourceType: TypeStorage, Quantity: one},
		{SKUCode: "sku-storage-500g", ResourceType: TypeStorage, Quantity: one},
	}, skus, maps, true); err == nil {
		t.Fatal("two storage lines must fail")
	}
	if _, err := ShapePlan([]PlanItem{{SKUCode: "sku-gpu-a100", ResourceType: TypeCompute, Quantity: one}}, skus, maps, true); err == nil {
		t.Fatal("gpu only must fail")
	}
	if _, err := ShapePlan([]PlanItem{
		{SKUCode: "sku-gpu-a100", ResourceType: TypeCompute, Quantity: one},
		{SKUCode: "sku-storage-100g", ResourceType: TypeStorage, Quantity: one},
		{SKUCode: "sku-token-chat", ResourceType: TypeToken, Quantity: one},
	}, skus, maps, true); err == nil {
		t.Fatal("token must fail")
	}
}

func TestScenarioCodeAndRequiredTypes(t *testing.T) {
	if !ValidScenarioCode("inference") || !ValidScenarioCode("a") || !ValidScenarioCode("train-1") {
		t.Fatal("expected legal codes")
	}
	for _, code := range []string{"", "CODE", "a b", "1gpu", "-hpc", "ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"} {
		if ValidScenarioCode(code) {
			t.Fatalf("accepted %q", code)
		}
	}
	missing := missingRequiredTypes([]string{"compute", "storage", "network"}, []BundleItem{{Type: TypeCompute}})
	if len(missing) != 2 {
		t.Fatalf("%v", missing)
	}
	if missingRequiredTypes(nil, []BundleItem{{Type: TypeStorage}}) != nil {
		t.Fatal("general has no extra requirements")
	}
}

func TestSKUDeleteBlockIgnoresReleasedHistory(t *testing.T) {
	if skuDeleteBlock(0, 0, 0) != "" {
		t.Fatal("released instances and past orders must not block catalog delete")
	}
	if skuDeleteBlock(0, 0, 1) == "" {
		t.Fatal("live instance must block")
	}
	if skuDeleteBlock(1, 0, 0) == "" || skuDeleteBlock(0, 1, 0) == "" {
		t.Fatal("bundle and mapping must block")
	}
}

func TestSaleWindowAndEnforcedModels(t *testing.T) {
	now := time.Date(2026, 9, 22, 0, 0, 0, 0, time.UTC)
	open := SKU{Status: StatusOnSale}
	if !withinSaleWindow(open, now) {
		t.Fatal("open")
	}
	closed := SKU{HasTo: true, EffectiveTo: now.Add(-time.Hour)}
	if withinSaleWindow(closed, now) {
		t.Fatal("expired sku must not sell")
	}
	if models := (Spec{Models: []string{"demo-gpu"}}).EnforcedModels(); len(models) != 0 {
		t.Fatal("models without enforce_models must not restrict the tenant")
	}
	if models := (Spec{EnforceModels: true, Models: []string{"demo-gpu"}}).EnforcedModels(); len(models) != 1 || models[0] != "demo-gpu" {
		t.Fatalf("%v", models)
	}
}

func TestAdjustStockKeepsUnknownSpecFields(t *testing.T) {
	next, err := adjustStockJSON([]byte(`{"stock":2,"note":"keep","capacity_gb":100}`), -1)
	if err != nil {
		t.Fatal(err)
	}
	spec := ParseSpec(next)
	if spec.Stock == nil || *spec.Stock != 1 || spec.CapacityGB != 100 {
		t.Fatalf("%s", next)
	}
	var obj map[string]any
	if err := json.Unmarshal(next, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["note"] != "keep" {
		t.Fatalf("dropped field: %s", next)
	}
	if _, err := adjustStockJSON(next, -5); !errors.Is(err, ErrInventory) {
		t.Fatalf("got %v", err)
	}
}
