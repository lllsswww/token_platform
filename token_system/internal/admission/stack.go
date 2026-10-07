package admission

import (
	"context"
	"log"
	"strings"
	"time"

	"token_system/internal/snapshot"
)

type Decision struct {
	Allow               bool
	RetryAfter          int
	Metric              string
	AcquiredConcurrency []string
	RedisUnavailable    bool
	// DegradeTo is the public model Route should map. Empty means no degrade.
	// The limiter never chooses a channel.
	DegradeTo string
	// Window is the fixed minute bucket used for TPM reconcile.
	Window string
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
	Sleep       func(time.Duration)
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
	dims.Model = strings.TrimSpace(dims.Model)
	dims.API = strings.TrimSpace(dims.API)
	combine := s.combine(snap)

	var concKeys []string
	degradeTo := ""
	degradePriority := 0
	degradeSet := false
	release := func() {
		for _, k := range concKeys {
			_ = s.Counter.Decr(context.Background(), k, 1)
		}
	}

	for _, metric := range RateMetrics {
		checks := ResolveRate(snap.RateLimits, dims, metric, combine)
		delta := int64(1)
		if metric == MetricTPM {
			delta = dims.Tokens
		}
		for _, chk := range checks {
			willDegrade := chk.Action == ActionDegrade && chk.DegradeTo != "" && chk.DegradeTo != dims.Model
			ok, ra, key, err := s.hit(ctx, chk, delta, s.now(), rollbackMode(chk, willDegrade))
			if err != nil {
				release()
				return s.onCounterErr(err), nil
			}
			if !ok && chk.Action == ActionQueue {
				ok, ra, key, err = s.waitQueue(ctx, chk, delta)
				if err != nil {
					release()
					return s.onCounterErr(err), nil
				}
			}
			if !ok && willDegrade {
				// The request still runs, so an over-limit concurrency slot must be
				// held and released with the request. Otherwise in-flight count leaks.
				if metric == MetricConcurrency && key != "" {
					concKeys = append(concKeys, key)
				}
				if !degradeSet || chk.Priority > degradePriority {
					degradeTo = chk.DegradeTo
					degradePriority = chk.Priority
					degradeSet = true
				}
				continue
			}
			if !ok {
				release()
				if ra <= 0 {
					ra = 1
				}
				return Decision{Allow: false, RetryAfter: ra, Metric: chk.Metric}, nil
			}
			if metric == MetricConcurrency {
				concKeys = append(concKeys, key)
			}
		}
	}
	return Decision{
		Allow:               true,
		AcquiredConcurrency: concKeys,
		DegradeTo:           degradeTo,
		Window:              WindowMinute(s.now()),
	}, nil
}

func rollbackMode(chk Check, willDegrade bool) bool {
	if chk.Metric == MetricConcurrency {
		return !willDegrade
	}
	return chk.Action == ActionQueue
}

func (s *Stack) hit(ctx context.Context, chk Check, delta int64, now time.Time, rollback bool) (bool, int, string, error) {
	key := chk.StorageKey(now, "")
	algo := NormalizeAlgo(chk.Algo)
	if chk.Metric == MetricConcurrency {
		algo = AlgoFixed
	}
	if algo == AlgoFixed {
		ttl := ruleTTL(chk)
		ok, _, err := s.Counter.IncrAllow(ctx, key, delta, chk.Threshold, ttl, rollback)
		if err != nil {
			return false, 1, key, err
		}
		if ok {
			return true, 0, key, nil
		}
		return false, RetryAfterWindow(now, chk.Metric, chk.WindowSec), key, nil
	}
	windowMS := int64(chk.WindowSec) * 1000
	if windowMS <= 0 {
		windowMS = int64(NormalizeWindow(chk.Metric, 0)) * 1000
	}
	res, err := s.Counter.AllowAlgo(ctx, AlgoOp{
		Algo:      algo,
		Key:       key,
		Delta:     delta,
		Threshold: chk.Threshold,
		WindowMS:  windowMS,
		TTLSec:    ruleTTL(chk),
		Rollback:  rollback,
		NowMS:     now.UnixMilli(),
		Member:    nextMember(now),
	})
	if err != nil {
		return false, 1, key, err
	}
	if res.Allowed {
		return true, 0, key, nil
	}
	ra := res.RetryAfter
	if ra <= 0 {
		ra = 1
	}
	return false, ra, key, nil
}

func (s *Stack) waitQueue(ctx context.Context, chk Check, delta int64) (bool, int, string, error) {
	wait := time.Duration(chk.MaxWaitMs) * time.Millisecond
	if wait <= 0 {
		wait = 200 * time.Millisecond
	}
	deadline := s.now().Add(wait)
	var ra int
	var key string
	for s.now().Before(deadline) {
		step := 25 * time.Millisecond
		if remain := deadline.Sub(s.now()); remain < step {
			step = remain
		}
		if step <= 0 {
			break
		}
		s.wait(ctx, step)
		if ctx != nil && ctx.Err() != nil {
			return false, 1, key, nil
		}
		var err error
		var ok bool
		ok, ra, key, err = s.hit(ctx, chk, delta, s.now(), true)
		if err != nil || ok {
			return ok, ra, key, err
		}
	}
	if ra <= 0 {
		ra = 1
	}
	return false, ra, key, nil
}

func (s *Stack) wait(ctx context.Context, d time.Duration) {
	if s != nil && s.Sleep != nil {
		s.Sleep(d)
		return
	}
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	if ctx == nil {
		<-timer.C
		return
	}
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func ruleTTL(chk Check) int64 {
	if chk.Metric == MetricConcurrency {
		return 3600
	}
	w := chk.WindowSec
	if w <= 0 {
		w = NormalizeWindow(chk.Metric, 0)
	}
	if chk.Metric == MetricQPS && w <= 1 {
		return 3
	}
	algo := NormalizeAlgo(chk.Algo)
	if algo == AlgoSliding || algo == AlgoTokenBucket {
		ttl := int64(w) * 2
		if ttl < 2 {
			return 2
		}
		return ttl
	}
	if w <= 60 {
		return 90
	}
	return int64(w) + 30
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
		key := chk.StorageKey(s.now(), window)
		algo := NormalizeAlgo(chk.Algo)
		if chk.Metric == MetricConcurrency {
			algo = AlgoFixed
		}
		if algo != AlgoFixed {
			windowMS := int64(chk.WindowSec) * 1000
			if windowMS <= 0 {
				windowMS = int64(NormalizeWindow(chk.Metric, 0)) * 1000
			}
			if _, err := s.Counter.AllowAlgo(ctx, AlgoOp{
				Algo:      algo,
				Key:       key,
				Delta:     delta,
				Threshold: 0,
				WindowMS:  windowMS,
				TTLSec:    ruleTTL(chk),
				NowMS:     s.now().UnixMilli(),
				Member:    nextMember(s.now()),
			}); err != nil {
				log.Printf("admission tpm reconcile: %v", err)
			}
			continue
		}
		if delta > 0 {
			if _, _, err := s.Counter.IncrAllow(ctx, key, delta, 0, ruleTTL(chk), false); err != nil {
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

func (s *Stack) ReadLevel(ctx context.Context, key, algo string) (int64, error) {
	if s == nil || s.Counter == nil {
		return 0, nil
	}
	return s.Counter.Level(ctx, key, algo)
}
