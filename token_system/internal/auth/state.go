package auth

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const ssoStatePrefix = "admin:sso:"

type SSOState struct {
	IdPID    int64  `json:"idp_id"`
	Nonce    string `json:"nonce"`
	ReturnTo string `json:"return_to"`
	FailTo   string `json:"fail_to,omitempty"`
}

type StateStore interface {
	Put(ctx context.Context, state SSOState) (string, error)
	Take(ctx context.Context, key string) (SSOState, error)
}

type MemoryStateStore struct {
	mu    sync.Mutex
	items map[string]memState
	ttl   time.Duration
}

type memState struct {
	val     SSOState
	expires time.Time
}

func NewMemoryStateStore(ttl time.Duration) *MemoryStateStore {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &MemoryStateStore{items: map[string]memState{}, ttl: ttl}
}

func (s *MemoryStateStore) Put(_ context.Context, state SSOState) (string, error) {
	key := uuid.NewString()
	s.mu.Lock()
	s.items[key] = memState{val: state, expires: time.Now().Add(s.ttl)}
	s.mu.Unlock()
	return key, nil
}

func (s *MemoryStateStore) Take(_ context.Context, key string) (SSOState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[key]
	if !ok {
		return SSOState{}, ErrInvalidCredentials
	}
	delete(s.items, key)
	if time.Now().After(item.expires) {
		return SSOState{}, ErrInvalidCredentials
	}
	return item.val, nil
}

type RedisStateStore struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewRedisStateStore(rdb *redis.Client, ttl time.Duration) *RedisStateStore {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &RedisStateStore{rdb: rdb, ttl: ttl}
}

func (s *RedisStateStore) Put(ctx context.Context, state SSOState) (string, error) {
	key := uuid.NewString()
	raw, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	if err := s.rdb.Set(ctx, ssoStatePrefix+key, raw, s.ttl).Err(); err != nil {
		return "", err
	}
	return key, nil
}

func (s *RedisStateStore) Take(ctx context.Context, key string) (SSOState, error) {
	raw, err := s.rdb.Get(ctx, ssoStatePrefix+key).Result()
	if err != nil {
		if err == redis.Nil {
			return SSOState{}, ErrInvalidCredentials
		}
		return SSOState{}, err
	}
	_ = s.rdb.Del(ctx, ssoStatePrefix+key).Err()
	var st SSOState
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return SSOState{}, ErrInvalidCredentials
	}
	return st, nil
}
