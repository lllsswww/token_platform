package tokenstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// TryRedis connects without a password. Kept for callers that do not read REDIS_PASSWORD.
func TryRedis(addr string) (*redis.Client, error) {
	return TryRedisAuth(addr, "")
}

// TryRedisAuth connects with an optional password (REDIS_PASSWORD). An empty
// password sends no AUTH, which is the behavior before the password existed.
func TryRedisAuth(addr, password string) (*redis.Client, error) {
	addr = strings.TrimSpace(addr)
	switch strings.ToLower(addr) {
	case "", "off", "none", "disabled":
		return nil, fmt.Errorf("redis disabled")
	}
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, err
	}
	return rdb, nil
}

type RedisCache struct {
	RDB        *redis.Client
	TTL        time.Duration
	RevokedTTL time.Duration
}

func NewRedisCache(rdb *redis.Client, ttl, revokedTTL time.Duration) *RedisCache {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if revokedTTL <= 0 {
		revokedTTL = ttl
	}
	return &RedisCache{RDB: rdb, TTL: ttl, RevokedTTL: revokedTTL}
}

func (c *RedisCache) Get(ctx context.Context, hashHex string) (Record, bool, error) {
	raw, err := c.RDB.Get(ctx, CacheKeyPrefix+hashHex).Bytes()
	if err == redis.Nil {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, false, err
	}
	return rec, true, nil
}

func (c *RedisCache) Set(ctx context.Context, hashHex string, rec Record) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return c.RDB.Set(ctx, CacheKeyPrefix+hashHex, raw, c.TTL).Err()
}

func (c *RedisCache) Delete(ctx context.Context, hashHex string) error {
	return c.RDB.Del(ctx, CacheKeyPrefix+hashHex).Err()
}

func (c *RedisCache) MarkRevoked(ctx context.Context, hashHex string) error {
	return c.RDB.Set(ctx, RevokedKeyPrefix+hashHex, "1", c.RevokedTTL).Err()
}

func (c *RedisCache) IsRevoked(ctx context.Context, hashHex string) (bool, error) {
	n, err := c.RDB.Exists(ctx, RevokedKeyPrefix+hashHex).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (c *RedisCache) MarkBlacklisted(ctx context.Context, hashHex, prefix string, ttl time.Duration) error {
	if ttl < 0 {
		ttl = 0
	}
	if hashHex != "" {
		if err := c.RDB.Set(ctx, BlacklistPrefix+hashHex, "1", ttl).Err(); err != nil {
			return err
		}
	}
	if prefix != "" {
		if err := c.RDB.Set(ctx, BlacklistPfxKey+prefix, "1", ttl).Err(); err != nil {
			return err
		}
	}
	return nil
}

func (c *RedisCache) UnmarkBlacklisted(ctx context.Context, hashHex, prefix string) error {
	keys := make([]string, 0, 2)
	if hashHex != "" {
		keys = append(keys, BlacklistPrefix+hashHex)
	}
	if prefix != "" {
		keys = append(keys, BlacklistPfxKey+prefix)
	}
	if len(keys) == 0 {
		return nil
	}
	return c.RDB.Del(ctx, keys...).Err()
}

func (c *RedisCache) IsBlacklisted(ctx context.Context, hashHex, prefix string) (bool, error) {
	keys := make([]string, 0, 2)
	if hashHex != "" {
		keys = append(keys, BlacklistPrefix+hashHex)
	}
	if prefix != "" {
		keys = append(keys, BlacklistPfxKey+prefix)
	}
	if len(keys) == 0 {
		return false, nil
	}
	n, err := c.RDB.Exists(ctx, keys...).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}
