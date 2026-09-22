package catalog

import "testing"

func TestDefaultBillUnit(t *testing.T) {
	if DefaultBillUnit(TypeToken, BillMetered) != UnitMillionTokens {
		t.Fatal(DefaultBillUnit(TypeToken, BillMetered))
	}
	if DefaultBillUnit(TypeCompute, BillMetered) != UnitGPUSecond {
		t.Fatal(DefaultBillUnit(TypeCompute, BillMetered))
	}
	if DefaultBillUnit(TypeCompute, BillSubscription) != UnitMonth {
		t.Fatal(DefaultBillUnit(TypeCompute, BillSubscription))
	}
	if NormalizeBillUnit("image", TypeToken, BillMetered) != UnitImage {
		t.Fatal(NormalizeBillUnit("image", TypeToken, BillMetered))
	}
	if NormalizeBillUnit("nope", TypeStorage, BillSubscription) != UnitGBMonth {
		t.Fatal(NormalizeBillUnit("nope", TypeStorage, BillSubscription))
	}
}
