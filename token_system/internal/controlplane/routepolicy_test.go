package controlplane

import (
	"encoding/json"
	"strings"
	"testing"

	"token_system/internal/routing"
	"token_system/internal/snapshot"
	"token_system/internal/store"
)

func TestValidateRoutePolicyRejectsLoosening(t *testing.T) {
	one := 1
	proc := routing.ProcessPolicy{Attempts: 2, Sticky: "user", Cache: "exact"}
	row, err := validateRoutePolicy(routePolicyWrite{Scope: "model", PublicModel: strPtr("demo"), FailoverAttempts: &one, Cache: strPtr("off")}, proc)
	if err != nil || row.PublicModel != "demo" || row.FailoverAttempts == nil || *row.FailoverAttempts != 1 {
		t.Fatalf("row=%+v err=%v", row, err)
	}
	if _, err := validateRoutePolicy(routePolicyWrite{Scope: "model", PublicModel: strPtr("demo"), Sticky: strPtr("user")}, proc); err == nil {
		t.Fatal("sticky user must be rejected")
	}
	if _, err := validateRoutePolicy(routePolicyWrite{Scope: "tenant", TenantID: int64Ptr(2), PublicModel: strPtr("demo")}, proc); err == nil {
		t.Fatal("tenant scope cannot carry a model")
	}
	three := 3
	if _, err := validateRoutePolicy(routePolicyWrite{Scope: "model", PublicModel: strPtr("demo"), FailoverAttempts: &three}, proc); err == nil {
		t.Fatal("attempts cannot exceed the process cap")
	}
	off := routing.ProcessPolicy{Attempts: 1, Sticky: "off", Cache: "off"}
	if _, err := validateRoutePolicy(routePolicyWrite{Scope: "model", PublicModel: strPtr("demo"), Cache: strPtr("exact")}, off); err == nil {
		t.Fatal("cache exact cannot open the feature")
	}
}

func TestPoliciesForSnapshotDropsDisabled(t *testing.T) {
	one := 1
	got := policiesForSnapshot([]store.RoutePolicy{
		{Scope: "model", PublicModel: "demo", FailoverAttempts: &one, Status: "enabled"},
		{Scope: "model", PublicModel: "hidden", Status: "disabled", Cache: "off"},
	})
	if len(got) != 1 || got[0].PublicModel != "demo" {
		t.Fatalf("%+v", got)
	}
	raw, _ := json.Marshal(snapshot.Snapshot{Channels: []snapshot.ChannelMeta{{
		ID: 1, CredentialRef: "sealed", Credential: "plaintext-key",
		Slots: []snapshot.CredentialSlot{{Slot: 1, CredentialRef: "sealed-2", Credential: "plaintext-extra"}},
	}}})
	if strings.Contains(string(raw), "plaintext") {
		t.Fatalf("snapshot json leaked a key: %s", raw)
	}
}

func strPtr(s string) *string { return &s }
func int64Ptr(n int64) *int64 { return &n }
