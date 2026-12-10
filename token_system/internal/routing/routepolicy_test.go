package routing

import (
	"testing"

	"token_system/internal/snapshot"
)

func TestResolvePolicyTightensFieldByField(t *testing.T) {
	one := 1
	two := 2
	rows := []snapshot.RoutePolicy{
		{Scope: "tenant", TenantID: 2, Cache: "off"},
		{Scope: "tenant_model", TenantID: 2, PublicModel: "demo", FailoverAttempts: &one},
		{Scope: "model", PublicModel: "other", FailoverAttempts: &two},
	}
	got := ResolvePolicy(rows, 2, "demo", ProcessPolicy{Attempts: 2, Sticky: "user", Cache: "exact"})
	if got.Attempts != 1 || got.Cache != "off" || got.Sticky != "user" {
		t.Fatalf("merged %+v", got)
	}
	other := ResolvePolicy(rows, 2, "other", ProcessPolicy{Attempts: 2, Sticky: "user", Cache: "exact"})
	if other.Attempts != 2 || other.Cache != "off" {
		t.Fatalf("tenant cache applies, model attempts of another name do not raise this one: %+v", other)
	}
	closed := ResolvePolicy([]snapshot.RoutePolicy{{Scope: "model", PublicModel: "demo", Sticky: "user", Cache: "exact", FailoverAttempts: &two}}, 2, "demo", ProcessPolicy{Attempts: 1, Sticky: "off", Cache: "off"})
	if closed.Attempts != 1 || closed.Sticky != "off" || closed.Cache != "off" {
		t.Fatalf("a row cannot open a feature or raise attempts: %+v", closed)
	}
}

func TestSwitchableAndPriority(t *testing.T) {
	for _, code := range []int{0, 408, 429, 502, 503, 504, 529} {
		if !Switchable(code) {
			t.Fatalf("%d should switch", code)
		}
	}
	for _, code := range []int{200, 400, 401, 403, 404, 413, 422, 500} {
		if Switchable(code) {
			t.Fatalf("%d should stay", code)
		}
	}
	pool := []snapshot.RouteTarget{{ChannelID: 1, Priority: 0}, {ChannelID: 2, Priority: 5}, {ChannelID: 3, Priority: 5}}
	high := HighestPriority(pool)
	if len(high) != 2 || high[0].ChannelID != 2 {
		t.Fatalf("highest %+v", high)
	}
}
