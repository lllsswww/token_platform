package admission

import (
	"context"

	"github.com/redis/go-redis/v9"
)

// KEYS[1] key
// ARGV[1] delta  ARGV[2] threshold  ARGV[3] ttlSec  ARGV[4] rollback (1/0)
var incrAllowScript = redis.NewScript(`
local delta = tonumber(ARGV[1])
local threshold = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])
local rollback = tonumber(ARGV[4])
local n = redis.call('INCRBY', KEYS[1], delta)
if n == delta and ttl > 0 then
  redis.call('EXPIRE', KEYS[1], ttl)
end
if threshold > 0 and n > threshold then
  if rollback == 1 then
    n = redis.call('DECRBY', KEYS[1], delta)
  end
  return {0, n}
end
return {1, n}
`)

type RedisCounter struct {
	RDB *redis.Client
}

func NewRedisCounter(rdb *redis.Client) *RedisCounter {
	return &RedisCounter{RDB: rdb}
}

func (c *RedisCounter) IncrAllow(ctx context.Context, key string, delta, threshold, ttlSec int64, rollback bool) (bool, int64, error) {
	rb := int64(0)
	if rollback {
		rb = 1
	}
	res, err := incrAllowScript.Run(ctx, c.RDB, []string{key}, delta, threshold, ttlSec, rb).Int64Slice()
	if err != nil {
		return false, 0, err
	}
	if len(res) < 2 {
		return false, 0, nil
	}
	return res[0] == 1, res[1], nil
}

func (c *RedisCounter) Decr(ctx context.Context, key string, delta int64) error {
	n, err := c.RDB.DecrBy(ctx, key, delta).Result()
	if err != nil {
		return err
	}
	if n < 0 {
		_ = c.RDB.Set(ctx, key, 0, 0).Err()
	}
	return nil
}

func (c *RedisCounter) Get(ctx context.Context, key string) (int64, error) {
	n, err := c.RDB.Get(ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}
