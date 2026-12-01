package respcache

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// RedisKV uses the gateway's existing Redis client.
type RedisKV struct {
	RDB *redis.Client
}

func (r RedisKV) Get(ctx context.Context, key string) (string, error) {
	if r.RDB == nil {
		return "", errors.New("redis unavailable")
	}
	s, err := r.RDB.Get(ctx, key).Result()
	if err == redis.Nil {
		return "", nil
	}
	return s, err
}

func (r RedisKV) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	if r.RDB == nil {
		return errors.New("redis unavailable")
	}
	return r.RDB.Set(ctx, key, value, ttl).Err()
}

func (r RedisKV) Del(ctx context.Context, key string) error {
	if r.RDB == nil {
		return errors.New("redis unavailable")
	}
	return r.RDB.Del(ctx, key).Err()
}

// UnavailableKV fails every operation. The gateway uses it when Redis is down and the switch is exact.
type UnavailableKV struct{}

func (UnavailableKV) Get(context.Context, string) (string, error) {
	return "", errors.New("redis unavailable")
}

func (UnavailableKV) Set(context.Context, string, string, time.Duration) error {
	return errors.New("redis unavailable")
}

func (UnavailableKV) Del(context.Context, string) error {
	return errors.New("redis unavailable")
}

type memItem struct {
	val string
	exp time.Time
}

// Memory is an in-process fixture. It is not a stand-in for multi-instance Redis.
type Memory struct {
	mu      sync.Mutex
	data    map[string]memItem
	now     func() time.Time
	failGet int
	failSet int
	failDel int
	gets    int
	sets    int
	dels    int
}

func NewMemory() *Memory {
	return &Memory{data: map[string]memItem{}}
}

func (m *Memory) SetClock(now func() time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

func (m *Memory) FailNextGets(n int) {
	m.mu.Lock()
	m.failGet = n
	m.mu.Unlock()
}

func (m *Memory) FailNextSets(n int) {
	m.mu.Lock()
	m.failSet = n
	m.mu.Unlock()
}

func (m *Memory) FailNextDels(n int) {
	m.mu.Lock()
	m.failDel = n
	m.mu.Unlock()
}

func (m *Memory) Gets() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets
}

func (m *Memory) Sets() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sets
}

func (m *Memory) Dels() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.dels
}

func (m *Memory) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked(m.clock())
	return len(m.data)
}

func (m *Memory) clock() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Memory) expireLocked(now time.Time) {
	for k, item := range m.data {
		if !item.exp.IsZero() && !now.Before(item.exp) {
			delete(m.data, k)
		}
	}
}

func (m *Memory) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gets++
	if m.failGet > 0 {
		m.failGet--
		return "", errors.New("fixture get failed")
	}
	m.expireLocked(m.clock())
	item, ok := m.data[key]
	if !ok {
		return "", nil
	}
	return item.val, nil
}

func (m *Memory) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sets++
	if m.failSet > 0 {
		m.failSet--
		return errors.New("fixture set failed")
	}
	if m.data == nil {
		m.data = map[string]memItem{}
	}
	var exp time.Time
	if ttl > 0 {
		exp = m.clock().Add(ttl)
	}
	m.data[key] = memItem{val: value, exp: exp}
	return nil
}

func (m *Memory) Del(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dels++
	if m.failDel > 0 {
		m.failDel--
		return errors.New("fixture del failed")
	}
	delete(m.data, key)
	return nil
}

// PutRaw writes a value with no TTL. Tests use it to plant a dirty entry.
func (m *Memory) PutRaw(key, value string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string]memItem{}
	}
	m.data[key] = memItem{val: value}
}
