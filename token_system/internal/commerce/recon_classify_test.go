package commerce

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestClassifyReconMatched(t *testing.T) {
	st, reason := classifyRecon(classifyReconIn{
		BillAmount:   decimal.RequireFromString("1"),
		LedgerAmount: decimal.RequireFromString("1"),
		AmountGap:    decimal.Zero,
		TokenGap:     0,
		FundsStatus:  ReconMatched,
		GapLimit:     decimal.New(1, -8),
	})
	if st != ReconMatched || reason != "matched" {
		t.Fatalf("%s %s", st, reason)
	}
}

func TestClassifyReconPeriodSpendDrift(t *testing.T) {
	st, reason := classifyRecon(classifyReconIn{
		BillAmount:   decimal.RequireFromString("0.0001"),
		LedgerAmount: decimal.RequireFromString("0.0003"),
		AmountGap:    decimal.RequireFromString("0.0002"),
		TokenGap:     0,
		FundsStatus:  ReconMatched,
		GapLimit:     decimal.New(1, -8),
	})
	if st != ReconDrifted || reason != "period_spend_drift" {
		t.Fatalf("want drifted period_spend_drift got %s %s", st, reason)
	}
}

func TestClassifyReconTokenMismatch(t *testing.T) {
	st, reason := classifyRecon(classifyReconIn{
		BillAmount:   decimal.RequireFromString("1"),
		LedgerAmount: decimal.RequireFromString("1"),
		AmountGap:    decimal.Zero,
		TokenGap:     12,
		FundsStatus:  ReconMatched,
		GapLimit:     decimal.New(1, -8),
	})
	if st != ReconMismatched || reason != "token_mismatch" {
		t.Fatalf("%s %s", st, reason)
	}
}

func TestClassifyReconAmountMismatchWhenLedgerBelowBill(t *testing.T) {
	st, reason := classifyRecon(classifyReconIn{
		BillAmount:   decimal.RequireFromString("1"),
		LedgerAmount: decimal.RequireFromString("0.5"),
		AmountGap:    decimal.RequireFromString("0.5"),
		TokenGap:     0,
		FundsStatus:  ReconMatched,
		GapLimit:     decimal.New(1, -8),
	})
	if st != ReconMismatched || reason != "amount_mismatch" {
		t.Fatalf("%s %s", st, reason)
	}
}

func TestClassifyReconFundsMismatchWins(t *testing.T) {
	st, reason := classifyRecon(classifyReconIn{
		BillAmount:   decimal.RequireFromString("1"),
		LedgerAmount: decimal.RequireFromString("2"),
		AmountGap:    decimal.RequireFromString("1"),
		TokenGap:     0,
		FundsStatus:  ReconMismatched,
		GapLimit:     decimal.New(1, -8),
	})
	if st != ReconMismatched || reason != "funds_mismatch" {
		t.Fatalf("%s %s", st, reason)
	}
}

func TestMapErrorPeriodNotClosed(t *testing.T) {
	status, code, _ := MapError(ErrPeriodNotClosed)
	if status != 409 || code != "PERIOD_NOT_CLOSED" {
		t.Fatalf("%d %s", status, code)
	}
}
