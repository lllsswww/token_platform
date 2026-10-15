package compute

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"token_system/internal/store"
)

type memBook struct {
	mu    sync.Mutex
	pools map[int64]store.ComputePool
	inst  map[string]store.ComputeInstance
}

func newMemBook(pools ...store.ComputePool) *memBook {
	b := &memBook{
		pools: map[int64]store.ComputePool{},
		inst:  map[string]store.ComputeInstance{},
	}
	for _, p := range pools {
		b.pools[p.ID] = p
	}
	return b
}

func (m *memBook) GetComputePool(id int64) (store.ComputePool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.pools[id]
	if !ok {
		return store.ComputePool{}, sql.ErrNoRows
	}
	return p, nil
}

func (m *memBook) FirstActivePool(gpuType string) (store.ComputePool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var fallback store.ComputePool
	var hasFallback bool
	for _, p := range m.pools {
		if p.Status != store.PoolActive {
			continue
		}
		if gpuType != "" && p.GPUType == gpuType {
			return p, nil
		}
		if !hasFallback || p.ID < fallback.ID {
			fallback = p
			hasFallback = true
		}
	}
	if gpuType != "" {
		for _, p := range m.pools {
			if p.Status == store.PoolActive {
				if !hasFallback || p.ID < fallback.ID {
					fallback = p
					hasFallback = true
				}
			}
		}
	}
	if !hasFallback {
		return store.ComputePool{}, sql.ErrNoRows
	}
	return fallback, nil
}

func (m *memBook) UsedGPUs(poolID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, in := range m.inst {
		if in.PoolID == poolID && store.OccupyingGPUs(in.Status) {
			n += in.GPUCount
		}
	}
	return n, nil
}

func (m *memBook) GetComputeInstance(id string) (store.ComputeInstance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.inst[id]
	if !ok {
		return store.ComputeInstance{}, sql.ErrNoRows
	}
	return in, nil
}

func (m *memBook) FindRunningInstance(poolID int64, model string) (store.ComputeInstance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, in := range m.inst {
		if in.PoolID == poolID && in.Model == model && in.Status == store.InstRunning {
			return in, nil
		}
	}
	return store.ComputeInstance{}, sql.ErrNoRows
}

func (m *memBook) FindRunningByModel(model string) (store.ComputeInstance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, in := range m.inst {
		if in.Model == model && in.Status == store.InstRunning {
			return in, nil
		}
	}
	return store.ComputeInstance{}, sql.ErrNoRows
}

func (m *memBook) InsertComputeInstance(in store.ComputeInstance) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inst[in.InstanceID] = in
	return nil
}

func (m *memBook) SetComputeInstanceStatus(id, status string, started, released *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.inst[id]
	if !ok {
		return sql.ErrNoRows
	}
	in.Status = status
	if started != nil {
		in.StartedAt = started
	}
	if released != nil {
		in.ReleasedAt = released
	}
	m.inst[id] = in
	return nil
}

func (m *memBook) TouchComputeLastActive(id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, ok := m.inst[id]
	if !ok {
		return sql.ErrNoRows
	}
	t := at.UTC()
	in.LastActiveAt = &t
	m.inst[id] = in
	return nil
}

// memGuard tracks instance IDs bound to non-RELEASED catalog resources (tests).
type memGuard struct {
	mu   sync.Mutex
	active map[string]bool
}

func newMemGuard(ids ...string) *memGuard {
	g := &memGuard{active: map[string]bool{}}
	for _, id := range ids {
		g.active[id] = true
	}
	return g
}

func (g *memGuard) HasActiveResourceInstance(_ context.Context, instanceID string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.active[instanceID], nil
}

func (m *memBook) ListComputeInstances(q store.ComputeInstanceQuery) ([]store.ComputeInstance, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.ComputeInstance, 0)
	for _, in := range m.inst {
		if q.PoolID > 0 && in.PoolID != q.PoolID {
			continue
		}
		if q.Model != "" && in.Model != q.Model {
			continue
		}
		if q.Status != "" && in.Status != q.Status {
			continue
		}
		out = append(out, in)
	}
	return out, nil
}

func (m *memBook) ListComputePools() ([]store.ComputePool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.ComputePool, 0, len(m.pools))
	for _, p := range m.pools {
		out = append(out, p)
	}
	return out, nil
}
