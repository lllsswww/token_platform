package catalog

import "testing"

// PlanItem.Quantity is not in the JSON; every saved-plan path rebuilds it.
func TestHydratedPlanRebuildsQuantity(t *testing.T) {
	plan := hydratedPlan([]byte(`[{"sku_code":"a","quantity":"3"},{"sku_code":"b","quantity":"0"},{"sku_code":"c"},{"sku_code":"d","quantity":"x"}]`))
	want := map[string]string{"a": "3", "b": "1", "c": "1", "d": "1"}
	if len(plan) != 4 {
		t.Fatalf("len = %d", len(plan))
	}
	for _, it := range plan {
		if it.Quantity.String() != want[it.SKUCode] {
			t.Errorf("%s: quantity %s, want %s", it.SKUCode, it.Quantity, want[it.SKUCode])
		}
	}
	if got := stockNeed(plan[0].Quantity); got != 3 {
		t.Errorf("stockNeed = %d, want 3", got)
	}
	if got := hydratedPlan(nil); len(got) != 0 {
		t.Errorf("empty plan = %v", got)
	}
}
