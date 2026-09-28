package admission

import (
	"context"
	"log"
	"time"

	"token_system/internal/snapshot"
)

type Decision struct {
	Allow               bool
	RetryAfter          int
	Metric              string
	AcquiredConcurrency []string
	RedisUnavailable    bool
}

type Reservation struct {
	Keys   []string
	Amount int64
}

type Stack struct {
	Counter     Counter
	FailPolicy  string
	Combine     string
	TPMFallback int64
	WarnPct     []int
	Now         func() time.Time
	OnQuotaWarn func(QuotaWarn)
	OnRedisFail func(error)
}

type QuotaWarn struct {
	Scope    string
	ScopeID  int64
	TenantID int64
	Period   string
	Used     int64
	Limit    int64
	Pct      int
}

type Limiter interface {
	Allow(ctx context.Context, snap *snapshot.Snapshot, dims Dims) (Decision, error)
}

func (s *Stack) Allow(ctx context.Context, snap *snapshot.Snapshot, dims Dims) (Decision, error) {
	return s.AllowRate(ctx, snap, dims)
}

func NewStack(counter Counter, failPolicy, combine string, tpmFallback int64) *Stack {
	if tpmFallback <= 0 {
		tpmFallback = 256
	}
	return &Stack{
		Counter:     counter,
		FailPolicy:  NormalizeFailPolicy(failPolicy),
		Combine:     NormalizeCombine(combine),
		TPMFallback: tpmFallback,
		WarnPct:     []int{80, 90},
		Now:         time.Now,
	}
}

func (s *Stack) combine(snap *snapshot.Snapshot) string {
	if snap != nil && snap.LimitCombine != "" {
		return NormalizeCombine(snap.LimitCombine)
	}
	return s.Combine
}

func (s *Stack) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Stack) onCounterErr(err error) Decision {
	log.Printf("admission redis: %v policy=%s", err, s.FailPolicy)
	if s.OnRedisFail != nil {
		s.OnRedisFail(err)
	}
	if s.FailPolicy == FailDeny {
		return Decision{Allow: false, RetryAfter: 1, Metric: "redis", RedisUnavailable: true}
	}
	return Decision{Allow: true, RedisUnavailable: true}
}

func (s *Stack) AllowRate(ctx context.Context, snap *snapshot.Snapshot, dims Dims) (Decision, error) {
	if s == nil || s.Counter == nil {
		if s != nil && s.FailPolicy == FailDeny {
			return Decision{Allow: false, RetryAfter: 1, Metric: "redis", RedisUnavailable: true}, nil
		}
		return Decision{Allow: true}, nil
	}
	if snap == nil {
		empty := snapshot.Empty()
		snap = &empty
	}
	if dims.Tokens <= 0 {
		dims.Tokens = s.TPMFallback
	}
	now := s.now()
	window := WindowMinute(now)
	retry := RetryAfterSeconds(now)
	combine := s.combine(snap)

	var concKeys []string

	for _, metric := range RateMetrics {
		checks := ResolveRate(snap.RateLimits, dims, metric, combine)
		delta := int64(1)
		ttl := int64(90)
		rollback := false
		if metric == MetricTPM {
			delta = dims.Tokens
		}
		if metric == MetricConcurrency {
			rollback = true
			ttl = 3600
		}
		for _, chk := range checks {
			var key string
			if metric == MetricConcurrency {
				key = ConcurrencyKey(chk.Scope, chk.ScopeID)
			} else {
				key = RateKey(chk.Scope, chk.ScopeID, metric, window)
			}
			ok, _, err := s.Counter.IncrAllow(ctx, key, delta, chk.Threshold, ttl, rollback)
			if err != nil {
				for _, k := range concKeys {
					_ = s.Counter.Decr(context.Background(), k, 1)
				}
				return s.onCounterErr(err), nil
			}
			if !ok {
				for _, k := range concKeys {
					_ = s.Counter.Decr(context.Background(), k, 1)
				}
				ra := retry
				if metric == MetricConcurrency {
					ra = 1
				}
				return Decision{Allow: false, RetryAfter: ra, Metric: metric}, nil
			}
			if metric == MetricConcurrency {
				concKeys = append(concKeys, key)
			}
		}
	}
	return Decision{Allow: true, AcquiredConcurrency: concKeys}, nil
}

func (s *Stack) ReleaseConcurrency(ctx context.Context, keys []string) {
	if s == nil || s.Counter == nil {
		return
	}
	for _, key := range keys {
		if err := s.Counter.Decr(ctx, key, 1); err != nil {
			log.Printf("admission concurrency release: %v", err)
		}
	}
}

func (s *Stack) ReserveQuota(ctx context.Context, snap *snapshot.Snapshot, dims Dims) (Reservation, Decision, error) {
	empty := Reservation{}
	if s == nil || s.Counter == nil {
		if s != nil && s.FailPolicy == FailDeny {
			return empty, Decision{Allow: false, Metric: "redis", RedisUnavailable: true}, nil
		}
		return empty, Decision{Allow: true}, nil
	}
	if snap == nil {
		e := snapshot.Empty()
		snap = &e
	}
	checks := ResolveQuota(snap.Quotas, dims, s.combine(snap))
	if len(checks) == 0 {
		return empty, Decision{Allow: true}, nil
	}
	now := s.now()
	period := PeriodMonth(now)
	ttl := int64(40 * 24 * 3600)
	res := Reservation{Amount: 1, Keys: make([]string, 0, len(checks))}
	for _, chk := range checks {
		key := QuotaKey(chk.Scope, chk.ScopeID, period)
		ok, current, err := s.Counter.IncrAllow(ctx, key, 1, chk.Threshold, ttl, true)
		if err != nil {
			_ = s.RefundQuota(context.Background(), res)
			return empty, s.onCounterErr(err), nil
		}
		if !ok {
			_ = s.RefundQuota(context.Background(), res)
			return empty, Decision{Allow: false, Metric: "quota"}, nil
		}
		res.Keys = append(res.Keys, key)
		s.maybeWarn(chk, current, period, dims.TenantID)
	}
	return res, Decision{Allow: true}, nil
}

// ReconcileTPM applies the difference between estimated TPM (phase 04) and
// real total_tokens. This is quantity, not money. Window must be the one used at admission.
func (s *Stack) ReconcileTPM(ctx context.Context, snap *snapshot.Snapshot, dims Dims, estimated, actual int64, window string) {
	if s == nil || s.Counter == nil {
		return
	}
	delta := actual - estimated
	if delta == 0 {
		return
	}
	if snap == nil {
		empty := snapshot.Empty()
		snap = &empty
	}
	if window == "" {
		window = WindowMinute(s.now())
	}
	checks := ResolveRate(snap.RateLimits, dims, MetricTPM, s.combine(snap))
	for _, chk := range checks {
		key := RateKey(chk.Scope, chk.ScopeID, MetricTPM, window)
		if delta > 0 {
			if _, _, err := s.Counter.IncrAllow(ctx, key, delta, 0, 90, false); err != nil {
				log.Printf("admission tpm reconcile incr: %v", err)
			}
			continue
		}
		if err := s.Counter.Decr(ctx, key, -delta); err != nil {
			log.Printf("admission tpm reconcile decr: %v", err)
		}
	}
}

func (s *Stack) RefundQuota(ctx context.Context, res Reservation) error {
	if s == nil || s.Counter == nil || res.Amount == 0 {
		return nil
	}
	for _, key := range res.Keys {
		if err := s.Counter.Decr(ctx, key, res.Amount); err != nil {
			log.Printf("admission quota refund: %v", err)
		}
	}
	return nil
}

func (s *Stack) maybeWarn(chk Check, used int64, period string, tenantID int64) {
	if chk.Threshold <= 0 || used <= 0 {
		return
	}
	tid := tenantID
	if tid <= 0 && chk.Scope == ScopeTenant {
		tid = chk.ScopeID
	}
	for _, w := range s.WarnPct {
		bound := (chk.Threshold * int64(w)) / 100
		if used-1 < bound && used >= bound {
			log.Printf(`{"event":"quota_threshold","scope":"%s","scope_id":%d,"used":%d,"limit":%d,"pct":%d}`,
				chk.Scope, chk.ScopeID, used, chk.Threshold, w)
			SafeNotify(s.OnQuotaWarn, QuotaWarn{
				Scope: chk.Scope, ScopeID: chk.ScopeID, TenantID: tid,
				Period: period, Used: used, Limit: chk.Threshold, Pct: w,
			})
		}
	}
}

func (s *Stack) Read(ctx context.Context, key string) (int64, error) {
	if s == nil || s.Counter == nil {
		return 0, nil
	}
	return s.Counter.Get(ctx, key)
}
