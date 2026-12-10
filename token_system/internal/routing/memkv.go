package routing

import (
	"context"
	"sync"
	"time"
)

type memItem struct {
	value string
	ttl   time.Duration
	exp   time.Time
}

// MemKV is an in-process fixture for sticky keys and slot counters.
// It does not stand in for two gateway processes sharing Redis.
type MemKV struct {
	mu    sync.Mutex
	data  map[string]memItem
	fail  bool
	now   func() time.Time
	sets  int
	gets  int
	incrs int
}

func NewMemKV() *MemKV {
	return &MemKV{data: map[string]memItem{}}
}

func (m *MemKV) Fail(on bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.fail = on
	m.mu.Unlock()
}

func (m *MemKV) clock() time.Time {
	if m != nil && m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *MemKV) Get(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gets++
	if m.fail {
		return "", errMemFail
	}
	item, ok := m.data[key]
	if !ok || (!item.exp.IsZero() && !m.clock().Before(item.exp)) {
		delete(m.data, key)
		return "", ErrNotFound
	}
	return item.value, nil
}

func (m *MemKV) Set(_ context.Context, key, value string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sets++
	if m.fail {
		return errMemFail
	}
	if m.data == nil {
		m.data = map[string]memItem{}
	}
	item := memItem{value: value, ttl: ttl}
	if ttl > 0 {
		item.exp = m.clock().Add(ttl)
	}
	m.data[key] = item
	return nil
}

func (m *MemKV) Del(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errMemFail
	}
	delete(m.data, key)
	return nil
}

func (m *MemKV) Incr(_ context.Context, key string) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.incrs++
	if m.fail {
		return 0, errMemFail
	}
	if m.data == nil {
		m.data = map[string]memItem{}
	}
	item := m.data[key]
	n := int64(0)
	if item.value != "" {
		for _, r := range item.value {
			if r < '0' || r > '9' {
				n = 0
				break
			}
			n = n*10 + int64(r-'0')
		}
	}
	n++
	item.value = itoa(n)
	m.data[key] = item
	return n, nil
}

func (m *MemKV) TTL(key string) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.data[key].ttl
}

func (m *MemKV) HasPrefix(prefix string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.data {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			return true
		}
	}
	return false
}

func (m *MemKV) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.data))
	for k := range m.data {
		out = append(out, k)
	}
	return out
}

func (m *MemKV) Sets() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sets
}

var errMemFail = errString("fixture store unavailable")

type errString string

func (e errString) Error() string { return string(e) }

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
