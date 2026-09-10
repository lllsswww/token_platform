package admission

import (
	"testing"

	"token_system/internal/snapshot"
)

func TestResolveRateInherit(t *testing.T) {
	rules := []snapshot.RateLimitRule{
		{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 100},
		{Scope: ScopeTenant, ScopeID: 2, Metric: MetricRPM, Threshold: 20},
		{Scope: ScopeToken, ScopeID: 9, Metric: MetricRPM, Threshold: 5},
	}
	dims := Dims{TenantID: 2, TokenID: 9}
	got := ResolveRate(rules, dims, MetricRPM, CombineInherit)
	if len(got) != 1 || got[0].Threshold != 5 || got[0].Scope != ScopeToken {
		t.Fatalf("inherit token: %+v", got)
	}
	got = ResolveRate(rules, Dims{TenantID: 2, TokenID: 8}, MetricRPM, CombineInherit)
	if len(got) != 1 || got[0].Threshold != 20 {
		t.Fatalf("inherit tenant: %+v", got)
	}
	got = ResolveRate(rules, Dims{TenantID: 3, TokenID: 8}, MetricRPM, CombineInherit)
	if len(got) != 1 || got[0].Threshold != 100 {
		t.Fatalf("inherit global: %+v", got)
	}
}

func TestResolveRateStricterUsesAllLayers(t *testing.T) {
	rules := []snapshot.RateLimitRule{
		{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 100},
		{Scope: ScopeTenant, ScopeID: 2, Metric: MetricRPM, Threshold: 20},
	}
	got := ResolveRate(rules, Dims{TenantID: 2, TokenID: 1}, MetricRPM, CombineStricter)
	if len(got) != 2 {
		t.Fatalf("want 2 checks, got %+v", got)
	}
}

func TestResolveQuotaZeroIsUnlimited(t *testing.T) {
	rules := []snapshot.QuotaRule{
		{Scope: ScopeTenant, ScopeID: 2, Period: PeriodMonthly, LimitValue: 0},
	}
	got := ResolveQuota(rules, Dims{TenantID: 2, TokenID: 1}, CombineInherit)
	if len(got) != 0 {
		t.Fatalf("zero should skip: %+v", got)
	}
}

func TestResolveQuotaInheritTokenOverTenant(t *testing.T) {
	rules := []snapshot.QuotaRule{
		{Scope: ScopeTenant, ScopeID: 2, Period: PeriodMonthly, LimitValue: 100},
		{Scope: ScopeToken, ScopeID: 9, Period: PeriodMonthly, LimitValue: 10},
	}
	got := ResolveQuota(rules, Dims{TenantID: 2, TokenID: 9}, CombineInherit)
	if len(got) != 1 || got[0].Threshold != 10 {
		t.Fatalf("%+v", got)
	}
}

func TestMemoryCounterRollback(t *testing.T) {
	c := NewMemoryCounter()
	ok, n, err := c.IncrAllow(nil, "k", 1, 1, 60, true)
	if err != nil || !ok || n != 1 {
		t.Fatalf("first %v %d %v", ok, n, err)
	}
	ok, n, err = c.IncrAllow(nil, "k", 1, 1, 60, true)
	if err != nil || ok || n != 1 {
		t.Fatalf("second should rollback used=%d allow=%v err=%v", n, ok, err)
	}
}

func TestStackRPMAndQuota(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{
		RateLimits: []snapshot.RateLimitRule{{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 1}},
		Quotas:     []snapshot.QuotaRule{{Scope: ScopeTenant, ScopeID: 2, Period: PeriodMonthly, LimitValue: 1}},
	}
	dims := Dims{TenantID: 2, TokenID: 1, Tokens: 8}
	d1, err := s.AllowRate(nil, snap, dims)
	if err != nil || !d1.Allow {
		t.Fatalf("first rate %+v %v", d1, err)
	}
	d2, err := s.AllowRate(nil, snap, dims)
	if err != nil || d2.Allow || d2.Metric != MetricRPM {
		t.Fatalf("second rate %+v %v", d2, err)
	}

	res, dq, err := s.ReserveQuota(nil, snap, dims)
	if err != nil || !dq.Allow || len(res.Keys) != 1 {
		t.Fatalf("first quota %+v %+v %v", res, dq, err)
	}
	_, dq, err = s.ReserveQuota(nil, snap, dims)
	if err != nil || dq.Allow {
		t.Fatalf("second quota should deny %+v %v", dq, err)
	}
	if err := s.RefundQuota(nil, res); err != nil {
		t.Fatal(err)
	}
	_, dq, err = s.ReserveQuota(nil, snap, dims)
	if err != nil || !dq.Allow {
		t.Fatalf("after refund %+v %v", dq, err)
	}
}

func TestNilCounterFailPolicy(t *testing.T) {
	deny := NewStack(nil, FailDeny, CombineInherit, 8)
	d, _ := deny.AllowRate(nil, &snapshot.Snapshot{}, Dims{TenantID: 1, TokenID: 1})
	if d.Allow {
		t.Fatal("deny policy should block without redis")
	}
	allow := NewStack(nil, FailAllow, CombineInherit, 8)
	d, _ = allow.AllowRate(nil, &snapshot.Snapshot{
		RateLimits: []snapshot.RateLimitRule{{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 1}},
	}, Dims{TenantID: 1, TokenID: 1})
	if !d.Allow {
		t.Fatal("allow policy should pass without redis")
	}
}

func TestReconcileTPMAdjustsDelta(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{
		RateLimits: []snapshot.RateLimitRule{
			{Scope: ScopeGlobal, Metric: MetricTPM, Threshold: 10000},
		},
	}
	dims := Dims{TenantID: 2, TokenID: 1, Tokens: 256}
	if _, err := s.AllowRate(nil, snap, dims); err != nil {
		t.Fatal(err)
	}
	window := WindowMinute(s.now())
	key := RateKey(ScopeGlobal, 0, MetricTPM, window)
	before, _ := mem.Get(nil, key)
	if before != 256 {
		t.Fatalf("before=%d", before)
	}
	s.ReconcileTPM(nil, snap, dims, 256, 20, window)
	after, _ := mem.Get(nil, key)
	if after != 20 {
		t.Fatalf("after=%d", after)
	}
	s.ReconcileTPM(nil, snap, dims, 20, 80, window)
	up, _ := mem.Get(nil, key)
	if up != 80 {
		t.Fatalf("up=%d", up)
	}
}
