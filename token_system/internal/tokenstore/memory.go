package tokenstore

import (
	"context"
	"sync"
)

type Memory struct {
	mu      sync.RWMutex
	byHash  map[string]Record
	revoked map[string]struct{}
}

func NewMemory() *Memory {
	return &Memory{
		byHash:  map[string]Record{},
		revoked: map[string]struct{}{},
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
