package admission

import (
	"context"
	"sync"
	"time"
)

// Counter is the Redis (or test) backend. Gateway must not keep per-user maps of its own.
type Counter interface {
	IncrAllow(ctx context.Context, key string, delta, threshold, ttlSec int64, rollback bool) (allowed bool, current int64, err error)
	Decr(ctx context.Context, key string, delta int64) error
	Get(ctx context.Context, key string) (int64, error)
}

type memEntry struct {
	n      int64
	expire time.Time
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
