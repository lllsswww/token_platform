package store

import "testing"

func TestMoneyEqual(t *testing.T) {
	if !MoneyEqual("0.37", "0.3700") {
		t.Fatal("scale")
	}
	if !MoneyEqual("1", "1.0000") {
		t.Fatal("whole")
	}
	if MoneyEqual("0.37", "0.38") || MoneyEqual("0.37001", "0.3700") || MoneyEqual("-1", "1") {
		t.Fatal("mismatch must stay false")
	}
}
