package admission

import (
	"context"
	"testing"
	"time"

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

func TestResolveRateKeepsClassicInheritAndAddsModel(t *testing.T) {
	rules := []snapshot.RateLimitRule{
		{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 100},
		{Scope: ScopeToken, ScopeID: 9, Metric: MetricRPM, Threshold: 5},
		{Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricRPM, Threshold: 1, PublicModel: "big"},
		{Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricRPM, Threshold: 1, PublicModel: "other"},
		{Scope: ScopeAPI, Metric: MetricQPS, Threshold: 3, PublicModel: "/v1/chat/completions"},
	}
	got := ResolveRate(rules, Dims{TenantID: 2, TokenID: 9, Model: "big", API: "/v1/chat/completions"}, MetricRPM, CombineInherit)
	if len(got) != 2 || got[0].Scope != ScopeToken || got[0].Threshold != 5 || got[1].Scope != ScopeTokenModel || got[1].Dim != "big" {
		t.Fatalf("%+v", got)
	}
	qps := ResolveRate(rules, Dims{API: "/v1/chat/completions/"}, MetricQPS, CombineInherit)
	if len(qps) != 1 || qps[0].Scope != ScopeAPI || qps[0].Threshold != 3 {
		t.Fatalf("qps %+v", qps)
	}
}

func TestQPSRetryAfterIsOneSecond(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	frozen := time.Date(2026, 10, 7, 10, 0, 30, 0, time.UTC)
	s.Now = func() time.Time { return frozen }
	snap := &snapshot.Snapshot{
		RateLimits: []snapshot.RateLimitRule{{Scope: ScopeGlobal, Metric: MetricQPS, Threshold: 1}},
	}
	dims := Dims{TenantID: 1, TokenID: 1}
	d1, err := s.AllowRate(nil, snap, dims)
	if err != nil || !d1.Allow {
		t.Fatalf("first %+v %v", d1, err)
	}
	d2, err := s.AllowRate(nil, snap, dims)
	if err != nil || d2.Allow || d2.Metric != MetricQPS || d2.RetryAfter != 1 {
		t.Fatalf("qps deny %+v %v", d2, err)
	}
}

func TestTokenModelOverLimitIs429Path(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricRPM, Threshold: 1, PublicModel: "big",
	}}}
	ok, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"})
	if err != nil || !ok.Allow {
		t.Fatalf("first %+v %v", ok, err)
	}
	denied, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"})
	if err != nil || denied.Allow || denied.RetryAfter <= 0 {
		t.Fatalf("deny %+v %v", denied, err)
	}
	other, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "cheap"})
	if err != nil || !other.Allow {
		t.Fatalf("other model should pass %+v %v", other, err)
	}
}

func TestDegradeReturnsModelWithoutDenying(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{
		{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 100, Action: ActionDeny},
		{Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricRPM, Threshold: 1, PublicModel: "big", Action: ActionDegrade, DegradeTo: "cheap", Priority: 2},
		{Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricQPS, Threshold: 1, PublicModel: "big", Action: ActionDegrade, DegradeTo: "tiny", Priority: 9},
	}}
	if _, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"}); err != nil {
		t.Fatal(err)
	}
	d, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"})
	if err != nil || !d.Allow || d.DegradeTo != "tiny" {
		t.Fatalf("higher priority degrade wins %+v %v", d, err)
	}
}

func TestDenyBeatsDegrade(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{
		{Scope: ScopeGlobal, Metric: MetricRPM, Threshold: 1, Action: ActionDeny},
		{Scope: ScopeTokenModel, ScopeID: 9, Metric: MetricRPM, Threshold: 1, PublicModel: "big", Action: ActionDegrade, DegradeTo: "cheap"},
	}}
	_, _ = s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"})
	d, err := s.AllowRate(nil, snap, Dims{TokenID: 9, Model: "big"})
	if err != nil || d.Allow || d.DegradeTo != "" || d.Metric != MetricRPM {
		t.Fatalf("deny must win %+v %v", d, err)
	}
}

func TestConcurrencyDegradeHoldsSlot(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeGlobal, Metric: MetricConcurrency, Threshold: 1, Action: ActionDegrade, DegradeTo: "cheap",
	}}}
	first, err := s.AllowRate(context.Background(), snap, Dims{TenantID: 1, TokenID: 1, Model: "big"})
	if err != nil || !first.Allow || first.DegradeTo != "" || len(first.AcquiredConcurrency) != 1 {
		t.Fatalf("first %+v %v", first, err)
	}
	second, err := s.AllowRate(context.Background(), snap, Dims{TenantID: 1, TokenID: 1, Model: "big"})
	if err != nil || !second.Allow || second.DegradeTo != "cheap" || len(second.AcquiredConcurrency) != 1 {
		t.Fatalf("degraded in-flight %+v %v", second, err)
	}
	n, err := s.Read(context.Background(), second.AcquiredConcurrency[0])
	if err != nil || n != 2 {
		t.Fatalf("held=%d err=%v", n, err)
	}
	s.ReleaseConcurrency(context.Background(), first.AcquiredConcurrency)
	s.ReleaseConcurrency(context.Background(), second.AcquiredConcurrency)
	n, err = s.Read(context.Background(), second.AcquiredConcurrency[0])
	if err != nil || n != 0 {
		t.Fatalf("released=%d err=%v", n, err)
	}
}

func TestBucketRetryRoundsUp(t *testing.T) {
	if got := bucketRetryAfter(1, 0, 1500, 1); got != 2 {
		t.Fatalf("partial second retry=%d", got)
	}
	if got := bucketRetryAfter(1, 0, 1000, 1); got != 1 {
		t.Fatalf("full second retry=%d", got)
	}
}

func TestTokenBucketLevelRefillsWhileIdle(t *testing.T) {
	mem := NewMemoryCounter()
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	mem.now = func() time.Time { return now }
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	s.Now = func() time.Time { return now }
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeGlobal, Metric: MetricQPS, Threshold: 1, Algo: AlgoTokenBucket, Window: 1,
	}}}
	if d, err := s.AllowRate(nil, snap, Dims{TenantID: 1}); err != nil || !d.Allow {
		t.Fatalf("allow %+v %v", d, err)
	}
	chk := checkFromRule(&snap.RateLimits[0], "")
	key := chk.StorageKey(now, "")
	used, err := s.ReadLevel(nil, key, AlgoTokenBucket)
	if err != nil || used != 1 {
		t.Fatalf("used=%d err=%v", used, err)
	}
	now = now.Add(time.Second)
	used, err = s.ReadLevel(nil, key, AlgoTokenBucket)
	if err != nil || used != 0 {
		t.Fatalf("refilled used=%d err=%v", used, err)
	}
}

func TestQueueTimeoutStillDenies(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	s.Sleep = func(d time.Duration) { now = now.Add(d) }
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeGlobal, Metric: MetricConcurrency, Threshold: 1, Action: ActionQueue, MaxWaitMs: 40,
	}}}
	first, err := s.AllowRate(context.Background(), snap, Dims{TenantID: 1, TokenID: 1})
	if err != nil || !first.Allow || len(first.AcquiredConcurrency) != 1 {
		t.Fatalf("hold %+v %v", first, err)
	}
	second, err := s.AllowRate(context.Background(), snap, Dims{TenantID: 1, TokenID: 1})
	if err != nil || second.Allow || second.RetryAfter <= 0 {
		t.Fatalf("queue timeout %+v %v", second, err)
	}
}

func TestQueueWaitsForTokenBucketRefill(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	s.Sleep = func(d time.Duration) { now = now.Add(d) }
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeGlobal, Metric: MetricQPS, Threshold: 1, Algo: AlgoTokenBucket, Window: 1, Action: ActionQueue, MaxWaitMs: 1500,
	}}}
	first, err := s.AllowRate(nil, snap, Dims{TenantID: 1, TokenID: 1})
	if err != nil || !first.Allow {
		t.Fatalf("first %+v %v", first, err)
	}
	second, err := s.AllowRate(nil, snap, Dims{TenantID: 1, TokenID: 1})
	if err != nil || !second.Allow {
		t.Fatalf("bucket should refill while queued %+v %v", second, err)
	}
}

func TestSlidingWindowExpires(t *testing.T) {
	mem := NewMemoryCounter()
	s := NewStack(mem, FailDeny, CombineInherit, 8)
	now := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	snap := &snapshot.Snapshot{RateLimits: []snapshot.RateLimitRule{{
		Scope: ScopeUser, ScopeID: 7, Metric: MetricQPS, Threshold: 1, Algo: AlgoSliding, Window: 1,
	}}}
	dims := Dims{UserID: 7}
	if d, err := s.AllowRate(nil, snap, dims); err != nil || !d.Allow {
		t.Fatalf("first %+v %v", d, err)
	}
	if d, err := s.AllowRate(nil, snap, dims); err != nil || d.Allow {
		t.Fatalf("second %+v %v", d, err)
	}
	now = now.Add(time.Second)
	if d, err := s.AllowRate(nil, snap, Dims{UserID: 8}); err != nil || !d.Allow {
		t.Fatalf("other user %+v %v", d, err)
	}
	if d, err := s.AllowRate(nil, snap, dims); err != nil || !d.Allow {
		t.Fatalf("after window %+v %v", d, err)
	}
}
