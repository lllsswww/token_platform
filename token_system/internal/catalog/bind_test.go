package catalog

import (
	"errors"
	"testing"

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
}
