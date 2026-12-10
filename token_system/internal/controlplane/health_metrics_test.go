package controlplane

import (
	"testing"

	"token_system/internal/observe"
)

func TestRollupUnknownIsNotZeroTraffic(t *testing.T) {
	down := rollupGatewayMetrics(nil, false)
	if down.MetricsOK || down.WindowOK || down.ErrorRate != 0 || down.Status429 != 0 {
		t.Fatalf("redis down: %+v", down)
	}
	empty := rollupGatewayMetrics([]observe.Snapshot{}, true)
	if !empty.MetricsOK || empty.WindowOK || len(empty.Instances) != 0 {
		t.Fatalf("no gateways: %+v", empty)
	}
}

func TestRollupMixedWindowIsUnknown(t *testing.T) {
	old := observe.Snapshot{Instance: "old", Requests: 100, Errors: 50, Status429: 9, RedisFail: 4, QPS: 1, P99MS: 10}
	fresh := observe.Snapshot{Instance: "new", RateWindowSec: 300, WindowRequests: 4, WindowErrors: 1, QPS: 2, P99MS: 30}
	got := rollupGatewayMetrics([]observe.Snapshot{old, fresh}, true)
	if got.WindowOK || got.Status429 != 0 || got.RedisFail != 0 || got.Requests != 0 {
		t.Fatalf("mixed snapshots must not invent a window: %+v", got)
	}
	if got.QPS != 3 || got.P99 != 30 {
		t.Fatalf("qps and p99 still come from the snapshots: %+v", got)
	}
	if redisFailFiring(got.WindowOK, got.RedisFail) {
		t.Fatal("a missing window must not raise redis:fail_policy")
	}
}

func TestRollupFiveMinuteRate(t *testing.T) {
	got := rollupGatewayMetrics([]observe.Snapshot{
		{Instance: "a", RateWindowSec: 300, WindowRequests: 80, WindowErrors: 4, Window429: 1, WindowRedisFail: 2, QPS: 1.5, P99MS: 20},
		{Instance: "b", RateWindowSec: 300, WindowRequests: 20, WindowErrors: 1, Window429: 0, WindowRedisFail: 0, QPS: 0.5, P99MS: 40},
	}, true)
	if !got.WindowOK || got.WindowIdle || got.Requests != 100 || got.ErrorRate != 0.05 || got.Status429 != 1 || got.RedisFail != 2 {
		t.Fatalf("%+v", got)
	}
	if got.QPS != 2 || got.P99 != 40 || got.RateWindowSec != 300 {
		t.Fatalf("qps/p99/window: %+v", got)
	}
	if !redisFailFiring(got.WindowOK, got.RedisFail) {
		t.Fatal("windowed redis failures must fire")
	}
	idle := rollupGatewayMetrics([]observe.Snapshot{{Instance: "a", RateWindowSec: 300, P99MS: 5}}, true)
	if !idle.WindowOK || !idle.WindowIdle || idle.ErrorRate != 0 {
		t.Fatalf("idle window: %+v", idle)
	}
}
