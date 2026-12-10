package appconf

import (
	"strings"
	"testing"
	"time"
)

func TestGatewayRouteConfigDefaultsAndRejects(t *testing.T) {
	t.Setenv("FAILOVER_MAX_ATTEMPTS", "")
	t.Setenv("FAILOVER_TOTAL_BUDGET", "")
	t.Setenv("STICKY_ROUTE", "")
	t.Setenv("STICKY_ROUTE_TTL", "")
	t.Setenv("CHANNEL_KEY_ROTATION", "")
	cfg := Load()
	if cfg.GatewayRouteErr != nil || cfg.FailoverMaxAttempts != 1 || cfg.FailoverBudgetSet || cfg.StickyRoute != "off" || cfg.StickyRouteTTL != 10*time.Minute || cfg.ChannelKeyRotation != "off" {
		t.Fatalf("defaults %+v err=%v", cfg, cfg.GatewayRouteErr)
	}
	t.Setenv("FAILOVER_MAX_ATTEMPTS", "2")
	t.Setenv("FAILOVER_TOTAL_BUDGET", "500ms")
	t.Setenv("STICKY_ROUTE", "user")
	t.Setenv("STICKY_ROUTE_TTL", "30h")
	t.Setenv("CHANNEL_KEY_ROTATION", "on")
	cfg = Load()
	if cfg.GatewayRouteErr != nil || cfg.FailoverMaxAttempts != 2 || !cfg.FailoverBudgetSet || cfg.FailoverTotalBudget != time.Second || cfg.StickyRoute != "user" || cfg.StickyRouteTTL != 24*time.Hour || cfg.ChannelKeyRotation != "on" {
		t.Fatalf("clamped %+v err=%v", cfg, cfg.GatewayRouteErr)
	}
	for _, pair := range [][2]string{
		{"FAILOVER_MAX_ATTEMPTS", "4"},
		{"FAILOVER_TOTAL_BUDGET", "soon"},
		{"STICKY_ROUTE", "session"},
		{"STICKY_ROUTE_TTL", "later"},
		{"CHANNEL_KEY_ROTATION", "maybe"},
	} {
		t.Setenv("FAILOVER_MAX_ATTEMPTS", "1")
		t.Setenv("FAILOVER_TOTAL_BUDGET", "")
		t.Setenv("STICKY_ROUTE", "off")
		t.Setenv("STICKY_ROUTE_TTL", "10m")
		t.Setenv("CHANNEL_KEY_ROTATION", "off")
		t.Setenv(pair[0], pair[1])
		cfg = Load()
		if cfg.GatewayRouteErr == nil || !strings.Contains(cfg.GatewayRouteErr.Error(), pair[0]) {
			t.Fatalf("%s=%s err=%v", pair[0], pair[1], cfg.GatewayRouteErr)
		}
	}
}
