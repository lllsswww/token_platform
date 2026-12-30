package store

import (
	"strconv"
	"strings"
	"testing"
)

func TestChallengeAmountStaysHiddenRange(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 300; i++ {
		got, err := newChallengeAmount()
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(got, ".")
		if len(parts) != 2 || len(parts[1]) != 2 {
			t.Fatalf("amount %q", got)
		}
		whole, err := strconv.Atoi(parts[0])
		if err != nil || whole < 0 || whole > 9 {
			t.Fatalf("amount %q", got)
		}
		cents, err := strconv.Atoi(parts[1])
		if err != nil || cents < 0 || cents > 99 || (whole == 0 && cents == 0) {
			t.Fatalf("amount %q", got)
		}
		if !MoneyEqual(got, got) {
			t.Fatalf("not equal to itself: %s", got)
		}
		seen[got] = true
	}
	if len(seen) < 20 {
		t.Fatalf("amount looks stuck, only %d distinct values", len(seen))
	}
	if kycPaymentMaxAttempts != 3 {
		t.Fatalf("attempts = %d, want 3", kycPaymentMaxAttempts)
	}
}
