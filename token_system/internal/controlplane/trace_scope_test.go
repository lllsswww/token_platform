package controlplane

import (
	"testing"

	"token_system/internal/observe"
)

func TestTenantTraceHidesSpansWithoutUsage(t *testing.T) {
	spans := []observe.Span{{Name: "auth"}}
	steps := []observe.Step{{Type: observe.StepGeneration, TenantID: 7}}

	hidden, own := applyTenantTraceScope(true, 7, false, spans, steps)
	if len(hidden) != 0 || len(own) != 1 {
		t.Fatalf("without usage, spans hidden and own steps kept: spans=%d steps=%d", len(hidden), len(own))
	}
	shown, _ := applyTenantTraceScope(true, 7, true, spans, steps)
	if len(shown) != 1 {
		t.Fatal("usage for this tenant reveals the gate timeline")
	}
	_, other := applyTenantTraceScope(true, 9, false, spans, steps)
	if len(other) != 0 {
		t.Fatal("another tenant's steps are dropped")
	}
	platform, _ := applyTenantTraceScope(false, 0, false, spans, steps)
	if len(platform) != 1 {
		t.Fatal("a platform session keeps spans")
	}
}

func TestFilterLedgerTenant(t *testing.T) {
	raw := []any{
		map[string]any{"tenant_id": float64(7), "amount": "1"},
		map[string]any{"tenant_id": float64(8), "amount": "2"},
		map[string]any{"amount": "3"},
	}
	got, ok := filterLedgerTenant(raw, 7).([]any)
	if !ok || len(got) != 1 {
		t.Fatalf("kept %#v", filterLedgerTenant(raw, 7))
	}
	if filterLedgerTenant("nope", 7) == nil {
		t.Fatal("a bad payload is an empty list, not nil")
	}
}
