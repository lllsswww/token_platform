package billing

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func TestEvaluateBudgetsDeny(t *testing.T) {
	hits := []budgetHit{
		{ID: 1, Scope: "token", Action: budgetActionDeny, Limit: decimal.RequireFromString("10"), Spent: decimal.RequireFromString("8")},
	}
	dec := EvaluateBudgets(hits, decimal.RequireFromString("3"))
	if !dec.Deny || dec.Scope != "token" {
		t.Fatalf("want deny token, got %+v", dec)
	}
	if !errors.Is(wrapBudget(dec), ErrBudgetExceeded) && wrapBudget(dec) == nil {
		t.Fatal("expected ErrBudgetExceeded path")
	}
}

func TestEvaluateBudgetsWarnOnly(t *testing.T) {
	hits := []budgetHit{
		{ID: 2, Scope: "member", Action: budgetActionWarn, Limit: decimal.RequireFromString("5"), Spent: decimal.RequireFromString("4")},
	}
	dec := EvaluateBudgets(hits, decimal.RequireFromString("2"))
	if dec.Deny || !dec.Warn || dec.Scope != "member" {
		t.Fatalf("want warn member, got %+v", dec)
	}
}

func TestEvaluateBudgetsUnderLimit(t *testing.T) {
	hits := []budgetHit{
		{ID: 3, Scope: "tenant", Action: budgetActionDeny, Limit: decimal.RequireFromString("100"), Spent: decimal.RequireFromString("10")},
	}
	dec := EvaluateBudgets(hits, decimal.RequireFromString("1"))
	if dec.Deny || dec.Warn {
		t.Fatalf("under limit must allow: %+v", dec)
	}
}

func TestEvaluateBudgetsDenyBeatsWarn(t *testing.T) {
	hits := []budgetHit{
		{ID: 1, Scope: "tenant", Action: budgetActionWarn, Limit: decimal.RequireFromString("1"), Spent: decimal.Zero},
		{ID: 2, Scope: "token", Action: budgetActionDeny, Limit: decimal.RequireFromString("1"), Spent: decimal.Zero},
	}
	dec := EvaluateBudgets(hits, decimal.RequireFromString("2"))
	if !dec.Deny || dec.Scope != "token" {
		t.Fatalf("deny should win: %+v", dec)
	}
}

func wrapBudget(dec BudgetDecision) error {
	if !dec.Deny {
		return nil
	}
	return ErrBudgetExceeded
}
