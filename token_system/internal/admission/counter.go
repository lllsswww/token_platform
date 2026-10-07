package admission

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Counter is the Redis (or test) backend. Gateway must not keep per-user maps of its own.
type Counter interface {
	IncrAllow(ctx context.Context, key string, delta, threshold, ttlSec int64, rollback bool) (allowed bool, current int64, err error)
	Decr(ctx context.Context, key string, delta int64) error
	Get(ctx context.Context, key string) (int64, error)
	AllowAlgo(ctx context.Context, op AlgoOp) (AlgoResult, error)
	Level(ctx context.Context, key, algo string) (int64, error)
}

type slideEvent struct {
	ts int64
	w  int64
}

type memEntry struct {
	n            int64
	expire       time.Time
	slide        []slideEvent
	bucketSet    bool
	bucketToken  float64
	bucketTS     int64
	bucketCap    float64
	bucketWindow int64
}

// MemoryCounter is for tests only. Production uses Redis.
type MemoryCounter struct {
	mu   sync.Mutex
	data map[string]memEntry
	now  func() time.Time
}

func NewMemoryCounter() *MemoryCounter {
	return &MemoryCounter{
		data: map[string]memEntry{},
		now:  time.Now,
	}
}

func (m *MemoryCounter) IncrAllow(_ context.Context, key string, delta, threshold, ttlSec int64, rollback bool) (bool, int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	e := m.data[key]
	if !e.expire.IsZero() && now.After(e.expire) {
		e = memEntry{}
	}
	e.n += delta
	if e.expire.IsZero() && ttlSec > 0 {
		e.expire = now.Add(time.Duration(ttlSec) * time.Second)
	}
	if threshold > 0 && e.n > threshold {
		if rollback {
			e.n -= delta
			if e.n < 0 {
				e.n = 0
			}
		}
		m.data[key] = e
		return false, e.n, nil
	}
	m.data[key] = e
	return true, e.n, nil
}

func (m *MemoryCounter) Decr(_ context.Context, key string, delta int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.data[key]
	e.n -= delta
	if e.n < 0 {
		e.n = 0
	}
	m.data[key] = e
	return nil
}

func (m *MemoryCounter) Get(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	e := m.data[key]
	if !e.expire.IsZero() && now.After(e.expire) {
		return 0, nil
	}
	return e.n, nil
}

func (m *MemoryCounter) AllowAlgo(ctx context.Context, op AlgoOp) (AlgoResult, error) {
	switch NormalizeAlgo(op.Algo) {
	case AlgoSliding:
		return m.slide(op), nil
	case AlgoTokenBucket:
		return m.bucket(op), nil
	default:
		ok, n, err := m.IncrAllow(ctx, op.Key, op.Delta, op.Threshold, op.TTLSec, op.Rollback)
		if err != nil {
			return AlgoResult{}, err
		}
		ra := 0
		if !ok {
			ra = 1
		}
		return AlgoResult{Allowed: ok, Current: n, RetryAfter: ra}, nil
	}
}

func (m *MemoryCounter) Level(ctx context.Context, key, algo string) (int64, error) {
	switch NormalizeAlgo(algo) {
	case AlgoSliding:
		return m.slideLevel(key), nil
	case AlgoTokenBucket:
		return m.bucketLevel(key), nil
	default:
		return m.Get(ctx, key)
	}
}

func (m *MemoryCounter) slide(op AlgoOp) AlgoResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	window := op.WindowMS
	if window <= 0 {
		window = 60_000
	}
	e := m.data[op.Key]
	e.slide = keepSlide(e.slide, op.NowMS, window)
	if op.Threshold <= 0 {
		if op.Delta != 0 {
			e.slide = append(e.slide, slideEvent{ts: op.NowMS, w: op.Delta})
		}
		m.data[op.Key] = e
		return AlgoResult{Allowed: true, Current: slideSum(e.slide)}
	}
	sum := slideSum(e.slide)
	if sum+op.Delta > op.Threshold {
		m.data[op.Key] = e
		return AlgoResult{Allowed: false, Current: sum, RetryAfter: slideRetry(e.slide, op.NowMS, window)}
	}
	memberW := op.Delta
	if memberW == 0 {
		memberW = 1
	}
	e.slide = append(e.slide, slideEvent{ts: op.NowMS, w: memberW})
	m.data[op.Key] = e
	return AlgoResult{Allowed: true, Current: sum + memberW}
}

func (m *MemoryCounter) slideLevel(key string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.data[key]
	window := windowMSFromKey(key)
	e.slide = keepSlide(e.slide, m.now().UnixMilli(), window)
	m.data[key] = e
	return slideSum(e.slide)
}

func (m *MemoryCounter) bucket(op AlgoOp) AlgoResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	window := op.WindowMS
	if window <= 0 {
		window = 1000
	}
	e := m.data[op.Key]
	capacity := float64(op.Threshold)
	now := op.NowMS
	tokens := e.bucketToken
	if !e.bucketSet {
		if op.Threshold > 0 {
			tokens = capacity
		}
		e.bucketSet = true
		e.bucketTS = now
	} else if op.Threshold > 0 {
		tokens = refilledTokens(tokens, e.bucketTS, now, window, capacity)
	}
	if op.Threshold > 0 {
		e.bucketCap = capacity
		e.bucketWindow = window
	}
	if op.Threshold <= 0 {
		tokens -= float64(op.Delta)
		e.bucketToken = tokens
		e.bucketTS = now
		e.bucketSet = true
		m.data[op.Key] = e
		return AlgoResult{Allowed: true, Current: int64(math.Floor(tokens))}
	}
	need := float64(op.Delta)
	if need < 1 {
		need = 1
	}
	if tokens+1e-6 < need {
		retry := bucketRetryAfter(need, tokens, float64(window), capacity)
		e.bucketToken = tokens
		e.bucketTS = now
		e.bucketSet = true
		e.n = nonNegFloor(capacity - tokens)
		m.data[op.Key] = e
		return AlgoResult{Allowed: false, Current: e.n, RetryAfter: retry}
	}
	tokens -= need
	e.bucketToken = tokens
	e.bucketTS = now
	e.bucketSet = true
	e.n = nonNegFloor(capacity - tokens)
	m.data[op.Key] = e
	return AlgoResult{Allowed: true, Current: e.n}
}

func (m *MemoryCounter) bucketLevel(key string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.data[key]
	if !e.bucketSet || e.bucketCap <= 0 {
		return e.n
	}
	tokens := refilledTokens(e.bucketToken, e.bucketTS, m.now().UnixMilli(), e.bucketWindow, e.bucketCap)
	return nonNegFloor(e.bucketCap - tokens)
}

func keepSlide(events []slideEvent, now, window int64) []slideEvent {
	out := events[:0]
	for _, ev := range events {
		if now-ev.ts < window {
			out = append(out, ev)
		}
	}
	return out
}

func slideSum(events []slideEvent) int64 {
	var n int64
	for _, ev := range events {
		n += ev.w
	}
	return n
}

func slideRetry(events []slideEvent, now, window int64) int {
	if len(events) == 0 {
		return 1
	}
	oldest := events[0].ts
	for _, ev := range events[1:] {
		if ev.ts < oldest {
			oldest = ev.ts
		}
	}
	remain := window - (now - oldest)
	if remain <= 0 {
		return 1
	}
	sec := int((remain + 999) / 1000)
	if sec < 1 {
		return 1
	}
	return sec
}

func windowMSFromKey(key string) int64 {
	i := strings.LastIndex(key, ":")
	if i < 0 || i+1 >= len(key) {
		return 60_000
	}
	n, err := strconv.ParseInt(key[i+1:], 10, 64)
	if err != nil || n <= 0 {
		return 60_000
	}
	return n * 1000
}

func bucketRetryAfter(need, tokens, windowMS, capacity float64) int {
	if capacity <= 0 || windowMS <= 0 {
		return 1
	}
	retry := int(math.Ceil((need - tokens) * windowMS / (capacity * 1000)))
	if retry < 1 {
		return 1
	}
	return retry
}

func refilledTokens(tokens float64, ts, now, windowMS int64, capacity float64) float64 {
	if capacity <= 0 {
		return tokens
	}
	elapsed := now - ts
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 0 && windowMS > 0 {
		tokens += float64(elapsed) * capacity / float64(windowMS)
		if tokens > capacity {
			tokens = capacity
		}
	}
	return tokens
}

func nonNegFloor(v float64) int64 {
	n := int64(math.Floor(v))
	if n < 0 {
		return 0
	}
	return n
}
