package tokenstore

import (
	"context"
	"sync"
	"time"
)

type Memory struct {
	mu          sync.RWMutex
	byHash      map[string]Record
	revoked     map[string]struct{}
	blackHash   map[string]struct{}
	blackPrefix map[string]struct{}
}

func NewMemory() *Memory {
	return &Memory{
		byHash:      map[string]Record{},
		revoked:     map[string]struct{}{},
		blackHash:   map[string]struct{}{},
		blackPrefix: map[string]struct{}{},
	}
}

func (m *Memory) Put(hashHex string, rec Record) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byHash[hashHex] = rec
}

func (m *Memory) GetByHash(_ context.Context, hashHex string) (Record, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if _, ok := m.revoked[hashHex]; ok {
		return Record{Status: StatusRevoked}, nil
	}
	rec, ok := m.byHash[hashHex]
	if !ok {
		return Record{}, ErrNotFound
	}
	return rec, nil
}

func (m *Memory) Invalidate(_ context.Context, hashHex string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byHash, hashHex)
	m.revoked[hashHex] = struct{}{}
	return nil
}

func (m *Memory) TouchLastUsed(context.Context, int64) error { return nil }

func (m *Memory) ActivatePending(context.Context, int64) error { return nil }

func (m *Memory) Get(_ context.Context, hashHex string) (Record, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.byHash[hashHex]
	return rec, ok, nil
}

func (m *Memory) Set(_ context.Context, hashHex string, rec Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byHash[hashHex] = rec
	return nil
}

func (m *Memory) Delete(_ context.Context, hashHex string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byHash, hashHex)
	return nil
}

func (m *Memory) MarkRevoked(_ context.Context, hashHex string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.revoked[hashHex] = struct{}{}
	return nil
}

func (m *Memory) IsRevoked(_ context.Context, hashHex string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.revoked[hashHex]
	return ok, nil
}

func (m *Memory) MarkBlacklisted(_ context.Context, hashHex, prefix string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if hashHex != "" {
		m.blackHash[hashHex] = struct{}{}
	}
	if prefix != "" {
		m.blackPrefix[prefix] = struct{}{}
	}
	return nil
}

func (m *Memory) UnmarkBlacklisted(_ context.Context, hashHex, prefix string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if hashHex != "" {
		delete(m.blackHash, hashHex)
	}
	if prefix != "" {
		delete(m.blackPrefix, prefix)
	}
	return nil
}

func (m *Memory) IsBlacklisted(_ context.Context, hashHex, prefix string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if hashHex != "" {
		if _, ok := m.blackHash[hashHex]; ok {
			return true, nil
		}
	}
	if prefix != "" {
		if _, ok := m.blackPrefix[prefix]; ok {
			return true, nil
		}
	}
	return false, nil
}
