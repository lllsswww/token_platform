package admission

import (
	"context"
	"strconv"
	"strings"
	"time"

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

// KEYS[1] zset
// ARGV: now_ms, window_ms, delta, threshold, member, ttl_sec
// Member weight is the integer prefix before '|'. Threshold <= 0 records a signed adjustment.
var slideAllowScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local delta = tonumber(ARGV[3])
local threshold = tonumber(ARGV[4])
local member = ARGV[5]
local ttl = tonumber(ARGV[6])
if window == nil or window <= 0 then window = 60000 end
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)

local function weight_of(m)
  local w = string.match(m, '^(%-?%d+)|')
  return tonumber(w) or 0
end

local function total()
  local items = redis.call('ZRANGE', KEYS[1], 0, -1)
  local sum = 0
  for i = 1, #items do
    sum = sum + weight_of(items[i])
  end
  return sum
end

local function retry_after()
  local oldest = redis.call('ZRANGE', KEYS[1], 0, 0, 'WITHSCORES')
  if oldest[2] == nil then return 1 end
  local remain = window - (now - tonumber(oldest[2]))
  if remain <= 0 then return 1 end
  local sec = math.floor((remain + 999) / 1000)
  if sec < 1 then return 1 end
  return sec
end

if threshold == nil or threshold <= 0 then
  if delta ~= 0 then
    redis.call('ZADD', KEYS[1], now, tostring(delta) .. '|' .. member)
    if ttl ~= nil and ttl > 0 then redis.call('EXPIRE', KEYS[1], ttl) end
  end
  return {1, total(), 0}
end

local sum = total()
if sum + delta > threshold then
  return {0, sum, retry_after()}
end
local w = delta
if w == 0 then w = 1 end
redis.call('ZADD', KEYS[1], now, tostring(w) .. '|' .. member)
if ttl ~= nil and ttl > 0 then redis.call('EXPIRE', KEYS[1], ttl) end
return {1, sum + w, 0}
`)

// KEYS[1] hash fields tokens, ts, used
// ARGV: now_ms, window_ms, delta, capacity, ttl_sec
// capacity <= 0 applies a signed token adjustment (TPM reconcile).
var bucketAllowScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local delta = tonumber(ARGV[3])
local capacity = tonumber(ARGV[4])
local ttl = tonumber(ARGV[5])
if window == nil or window <= 0 then window = 1000 end
local data = redis.call('HMGET', KEYS[1], 'tokens', 'ts')
local tokens = tonumber(data[1])
local ts = tonumber(data[2])
if tokens == nil then
  if capacity ~= nil and capacity > 0 then tokens = capacity else tokens = 0 end
  ts = now
elseif capacity ~= nil and capacity > 0 then
  local elapsed = now - ts
  if elapsed < 0 then elapsed = 0 end
  local refill = (elapsed * capacity) / window
  if refill > 0 then tokens = math.min(capacity, tokens + refill) end
end
if capacity == nil or capacity <= 0 then
  tokens = tokens - delta
  redis.call('HSET', KEYS[1], 'tokens', tostring(tokens))
  redis.call('HSET', KEYS[1], 'ts', tostring(now))
  if ttl ~= nil and ttl > 0 then redis.call('EXPIRE', KEYS[1], ttl) end
  return {1, math.floor(tokens), 0}
end
local need = delta
if need < 1 then need = 1 end
local function persist(used)
  redis.call('HSET', KEYS[1], 'tokens', tostring(tokens), 'ts', tostring(now), 'used', tostring(used), 'capacity', tostring(capacity))
  if ttl ~= nil and ttl > 0 then redis.call('EXPIRE', KEYS[1], ttl) end
end
if tokens + 1e-6 < need then
  local retry = math.ceil(((need - tokens) * window) / (capacity * 1000))
  if retry < 1 then retry = 1 end
  local used = math.floor(capacity - tokens)
  if used < 0 then used = 0 end
  persist(used)
  return {0, used, retry}
end
tokens = tokens - need
local used = math.floor(capacity - tokens)
if used < 0 then used = 0 end
persist(used)
return {1, used, 0}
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

func (c *RedisCounter) AllowAlgo(ctx context.Context, op AlgoOp) (AlgoResult, error) {
	if c == nil || c.RDB == nil {
		return AlgoResult{}, errRedisNil
	}
	switch NormalizeAlgo(op.Algo) {
	case AlgoSliding:
		window := op.WindowMS
		if window <= 0 {
			window = 60_000
		}
		member := op.Member
		if member == "" {
			member = strconv.FormatInt(op.NowMS, 10)
		}
		return c.runAlgo(slideAllowScript.Run(ctx, c.RDB, []string{op.Key}, op.NowMS, window, op.Delta, op.Threshold, member, op.TTLSec))
	case AlgoTokenBucket:
		window := op.WindowMS
		if window <= 0 {
			window = 1000
		}
		return c.runAlgo(bucketAllowScript.Run(ctx, c.RDB, []string{op.Key}, op.NowMS, window, op.Delta, op.Threshold, op.TTLSec))
	default:
		ok, n, err := c.IncrAllow(ctx, op.Key, op.Delta, op.Threshold, op.TTLSec, op.Rollback)
		if err != nil {
			return AlgoResult{}, err
		}
		ra := 0
		if !ok {
			ra = 1
		}
		return AlgoResult{Allowed: ok, Current: n, RetryAfter: ra}, nil
	}
}

func (c *RedisCounter) runAlgo(cmd *redis.Cmd) (AlgoResult, error) {
	res, err := cmd.Int64Slice()
	if err != nil {
		return AlgoResult{}, err
	}
	if len(res) < 3 {
		return AlgoResult{}, nil
	}
	return AlgoResult{Allowed: res[0] == 1, Current: res[1], RetryAfter: int(res[2])}, nil
}

func (c *RedisCounter) Level(ctx context.Context, key, algo string) (int64, error) {
	if c == nil || c.RDB == nil {
		return 0, nil
	}
	switch NormalizeAlgo(algo) {
	case AlgoSliding:
		now := time.Now().UnixMilli()
		window := windowMSFromKey(key)
		if err := c.RDB.ZRemRangeByScore(ctx, key, "-inf", strconv.FormatInt(now-window, 10)).Err(); err != nil && !isWrongType(err) {
			return 0, err
		}
		members, err := c.RDB.ZRange(ctx, key, 0, -1).Result()
		if err != nil {
			if err == redis.Nil || isWrongType(err) {
				return 0, nil
			}
			return 0, err
		}
		var sum int64
		for _, member := range members {
			sum += weightPrefix(member)
		}
		return sum, nil
	case AlgoTokenBucket:
		vals, err := c.RDB.HMGet(ctx, key, "tokens", "ts", "capacity", "used").Result()
		if err != nil {
			if isWrongType(err) {
				return 0, nil
			}
			return 0, err
		}
		if len(vals) < 4 || vals[0] == nil {
			return redisInt(vals, 3), nil
		}
		capacity := redisFloat(vals[2])
		if capacity <= 0 {
			return redisInt(vals, 3), nil
		}
		tokens := refilledTokens(redisFloat(vals[0]), redisInt(vals, 1), time.Now().UnixMilli(), windowMSFromKey(key), capacity)
		return nonNegFloor(capacity - tokens), nil
	default:
		n, err := c.Get(ctx, key)
		if isWrongType(err) {
			return 0, nil
		}
		return n, err
	}
}

func redisFloat(v any) float64 {
	switch t := v.(type) {
	case string:
		n, _ := strconv.ParseFloat(t, 64)
		return n
	case int64:
		return float64(t)
	case float64:
		return t
	default:
		return 0
	}
}

func redisInt(vals []any, i int) int64 {
	if i < 0 || i >= len(vals) || vals[i] == nil {
		return 0
	}
	switch t := vals[i].(type) {
	case string:
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	case int64:
		return t
	case float64:
		return int64(t)
	default:
		return 0
	}
}

func weightPrefix(member string) int64 {
	i := strings.IndexByte(member, '|')
	if i <= 0 {
		return 0
	}
	n, err := strconv.ParseInt(member[:i], 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func isWrongType(err error) bool {
	return err != nil && strings.Contains(err.Error(), "WRONGTYPE")
}

var errRedisNil = errString("redis counter is nil")

type errString string

func (e errString) Error() string { return string(e) }
