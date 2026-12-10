package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"token_system/internal/gateway/respcache"

	"github.com/redis/go-redis/v9"
)

// ErrNotFound is a missing sticky or counter key. Other errors are store failures.
var ErrNotFound = errors.New("not found")

// StringKV is the Redis (or fixture) store for sticky routes and key-slot counters.
// A Redis error must not follow REDIS_FAIL_POLICY. Callers skip the optimization and continue.
type StringKV interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
	Del(ctx context.Context, key string) error
	Incr(ctx context.Context, key string) (int64, error)
}

// RedisKV uses the gateway Redis client.
type RedisKV struct {
	RDB *redis.Client
}

func (r RedisKV) Get(ctx context.Context, key string) (string, error) {
	if r.RDB == nil {
		return "", errors.New("redis unavailable")
	}
	s, err := r.RDB.Get(ctx, key).Result()
	if err == redis.Nil {
		return "", ErrNotFound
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

func (r RedisKV) Incr(ctx context.Context, key string) (int64, error) {
	if r.RDB == nil {
		return 0, errors.New("redis unavailable")
	}
	return r.RDB.Incr(ctx, key).Result()
}

// StickyKey isolates one tenant, one API key, one execution model, and one end user.
func StickyKey(tenantID, tokenID int64, model, user string) string {
	sum := sha256.Sum256([]byte(user))
	return fmt.Sprintf("route:sticky:v1:%d:%d:%s:%s", tenantID, tokenID, model, hex.EncodeToString(sum[:]))
}

// KeySlotKey is the per-channel counter that picks a starting credential slot.
func KeySlotKey(channelID int64) string {
	return fmt.Sprintf("route:keyslot:v1:%d", channelID)
}

// StickyUser reads the OpenAI-compatible user field.
// An empty string, non-JSON, a non-JSON content type, or a body over 256KB does not stick.
func StickyUser(contentType string, body []byte) (string, bool) {
	if len(body) > respcache.MaxRequestBytes {
		return "", false
	}
	ct := strings.ToLower(contentType)
	if !strings.Contains(ct, "json") {
		return "", false
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return "", false
	}
	s, ok := obj["user"].(string)
	if !ok || strings.TrimSpace(s) == "" {
		return "", false
	}
	return s, true
}

// FailoverPath is the three routes that may switch, stick, or rotate keys.
func FailoverPath(path string) bool {
	switch path {
	case "/v1/chat/completions", "/v1/completions", "/v1/embeddings":
		return true
	default:
		return false
	}
}
