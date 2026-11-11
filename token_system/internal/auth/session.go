package auth

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

var ErrNoSession = errors.New("no session")

const sessionKeyPrefix = "admin:session:"
const sessionUserPrefix = "admin:session:user:"
const sessionReauthPrefix = "admin:session:reauth:"

type SessionStore interface {
	Create(ctx context.Context, userID int64) (string, error)
	Get(ctx context.Context, sid string) (int64, error)
	Delete(ctx context.Context, sid string) error
	DeleteByUser(ctx context.Context, userID int64) error
	TTL() time.Duration
}

// ReauthStore remembers when a session last re-entered its password.
// MemoryStore and RedisStore both implement it; the controlplane type-asserts.
type ReauthStore interface {
	MarkReauth(ctx context.Context, sid string, at time.Time) error
	// LastReauth returns the zero time when the session never re-authenticated.
	LastReauth(ctx context.Context, sid string) (time.Time, error)
}

type MemoryStore struct {
	mu     sync.Mutex
	items  map[string]memSession
	byUser map[int64]map[string]struct{}
	ttl    time.Duration
}

type memSession struct {
	userID   int64
	expires  time.Time
	reauthAt time.Time
}

func NewMemoryStore(ttl time.Duration) *MemoryStore {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &MemoryStore{items: map[string]memSession{}, byUser: map[int64]map[string]struct{}{}, ttl: ttl}
}

func (s *MemoryStore) TTL() time.Duration { return s.ttl }

func (s *MemoryStore) Create(_ context.Context, userID int64) (string, error) {
	sid := uuid.NewString()
	s.mu.Lock()
	s.items[sid] = memSession{userID: userID, expires: time.Now().Add(s.ttl)}
	if s.byUser[userID] == nil {
		s.byUser[userID] = map[string]struct{}{}
	}
	s.byUser[userID][sid] = struct{}{}
	s.mu.Unlock()
	return sid, nil
}

func (s *MemoryStore) Get(_ context.Context, sid string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[sid]
	if !ok {
		return 0, ErrNoSession
	}
	if time.Now().After(item.expires) {
		delete(s.items, sid)
		s.dropUserSID(item.userID, sid)
		return 0, ErrNoSession
	}
	return item.userID, nil
}

func (s *MemoryStore) Delete(_ context.Context, sid string) error {
	s.mu.Lock()
	if item, ok := s.items[sid]; ok {
		s.dropUserSID(item.userID, sid)
	}
	delete(s.items, sid)
	s.mu.Unlock()
	return nil
}

func (s *MemoryStore) DeleteByUser(_ context.Context, userID int64) error {
	if userID <= 0 {
		return nil
	}
	s.mu.Lock()
	for sid := range s.byUser[userID] {
		delete(s.items, sid)
	}
	delete(s.byUser, userID)
	s.mu.Unlock()
	return nil
}

func (s *MemoryStore) MarkReauth(_ context.Context, sid string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[sid]
	if !ok || time.Now().After(item.expires) {
		return ErrNoSession
	}
	item.reauthAt = at
	s.items[sid] = item
	return nil
}

func (s *MemoryStore) LastReauth(_ context.Context, sid string) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[sid]
	if !ok || time.Now().After(item.expires) {
		return time.Time{}, ErrNoSession
	}
	return item.reauthAt, nil
}

func (s *MemoryStore) dropUserSID(userID int64, sid string) {
	set := s.byUser[userID]
	delete(set, sid)
	if len(set) == 0 {
		delete(s.byUser, userID)
	}
}

type RedisStore struct {
	rdb *redis.Client
	ttl time.Duration
}

func NewRedisStore(rdb *redis.Client, ttl time.Duration) *RedisStore {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &RedisStore{rdb: rdb, ttl: ttl}
}

func (s *RedisStore) TTL() time.Duration { return s.ttl }

func (s *RedisStore) Create(ctx context.Context, userID int64) (string, error) {
	sid := uuid.NewString()
	userKey := sessionUserPrefix + strconv.FormatInt(userID, 10)
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, sessionKeyPrefix+sid, strconv.FormatInt(userID, 10), s.ttl)
	pipe.SAdd(ctx, userKey, sid)
	pipe.Expire(ctx, userKey, s.ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", err
	}
	return sid, nil
}

func (s *RedisStore) Get(ctx context.Context, sid string) (int64, error) {
	raw, err := s.rdb.Get(ctx, sessionKeyPrefix+sid).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return 0, ErrNoSession
		}
		return 0, err
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, ErrNoSession
	}
	return id, nil
}

func (s *RedisStore) Delete(ctx context.Context, sid string) error {
	raw, err := s.rdb.Get(ctx, sessionKeyPrefix+sid).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	if err == nil {
		if id, perr := strconv.ParseInt(raw, 10, 64); perr == nil && id > 0 {
			_ = s.rdb.SRem(ctx, sessionUserPrefix+strconv.FormatInt(id, 10), sid).Err()
		}
	}
	return s.rdb.Del(ctx, sessionKeyPrefix+sid, sessionReauthPrefix+sid).Err()
}

func (s *RedisStore) MarkReauth(ctx context.Context, sid string, at time.Time) error {
	exists, err := s.rdb.Exists(ctx, sessionKeyPrefix+sid).Result()
	if err != nil {
		return err
	}
	if exists == 0 {
		return ErrNoSession
	}
	return s.rdb.Set(ctx, sessionReauthPrefix+sid, strconv.FormatInt(at.UnixMilli(), 10), s.ttl).Err()
}

func (s *RedisStore) LastReauth(ctx context.Context, sid string) (time.Time, error) {
	exists, err := s.rdb.Exists(ctx, sessionKeyPrefix+sid).Result()
	if err != nil {
		return time.Time{}, err
	}
	if exists == 0 {
		return time.Time{}, ErrNoSession
	}
	raw, err := s.rdb.Get(ctx, sessionReauthPrefix+sid).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return time.Time{}, nil
		}
		return time.Time{}, err
	}
	ms, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || ms <= 0 {
		return time.Time{}, nil
	}
	return time.UnixMilli(ms), nil
}

func (s *RedisStore) DeleteByUser(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return nil
	}
	userKey := sessionUserPrefix + strconv.FormatInt(userID, 10)
	sids, err := s.rdb.SMembers(ctx, userKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	keys := make([]string, 0, len(sids)+1)
	for _, sid := range sids {
		if sid != "" {
			keys = append(keys, sessionKeyPrefix+sid, sessionReauthPrefix+sid)
		}
	}
	keys = append(keys, userKey)
	return s.rdb.Del(ctx, keys...).Err()
}
