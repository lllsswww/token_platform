package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisBook struct {
	RDB *redis.Client
}

func NewRedisBook(rdb *redis.Client) *RedisBook {
	return &RedisBook{RDB: rdb}
}

func (b *RedisBook) ProbeOf(ctx context.Context, channelID int64) (Probe, bool) {
	if b == nil || b.RDB == nil {
		return Probe{}, false
	}
	raw, err := b.RDB.Get(ctx, probeKey(channelID)).Bytes()
	if err != nil {
		return Probe{}, false
	}
	var p Probe
	if err := json.Unmarshal(raw, &p); err != nil {
		return Probe{}, false
	}
	return p, true
}

func (b *RedisBook) SetProbe(ctx context.Context, p Probe) error {
	if b == nil || b.RDB == nil {
		return nil
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return b.RDB.Set(ctx, probeKey(p.ChannelID), raw, time.Hour).Err()
}

func (b *RedisBook) SetHealthyIDs(ctx context.Context, model string, ids []int64, ttl time.Duration) error {
	if b == nil || b.RDB == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	key := healthyKey(model)
	pipe := b.RDB.TxPipeline()
	pipe.Del(ctx, key)
	if len(ids) > 0 {
		members := make([]any, 0, len(ids))
		for _, id := range ids {
			members = append(members, strconv.FormatInt(id, 10))
		}
		pipe.SAdd(ctx, key, members...)
		pipe.Expire(ctx, key, ttl)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (b *RedisBook) BreakerOf(ctx context.Context, channelID int64) BreakerState {
	if b == nil || b.RDB == nil {
		return BreakerState{}
	}
	raw, err := b.RDB.Get(ctx, breakerKey(channelID)).Bytes()
	if err != nil {
		return BreakerState{}
	}
	var st BreakerState
	if err := json.Unmarshal(raw, &st); err != nil {
		return BreakerState{}
	}
	return st
}

func (b *RedisBook) TryHalfOpen(ctx context.Context, channelID int64, max int, openFor time.Duration) bool {
	if b == nil || b.RDB == nil {
		return false
	}
	st := b.BreakerOf(ctx, channelID)
	now := time.Now()
	if st.Effective(now) != BreakerHalf {
		return false
	}
	if st.State == BreakerOpen {
		next := BreakerState{State: BreakerHalf, Until: now.Add(openFor)}
		raw, _ := json.Marshal(next)
		_ = b.RDB.Set(ctx, breakerKey(channelID), raw, openFor+time.Minute).Err()
		_ = b.RDB.Del(ctx, halfKey(channelID)).Err()
	}
	n, err := b.RDB.Incr(ctx, halfKey(channelID)).Result()
	if err != nil {
		return false
	}
	_ = b.RDB.Expire(ctx, halfKey(channelID), openFor+time.Minute).Err()
	return n <= int64(max)
}

func (b *RedisBook) RecordResult(ctx context.Context, channelID int64, success bool, pol BreakerPolicy) {
	if b == nil || b.RDB == nil {
		return
	}
	now := time.Now()
	st := b.BreakerOf(ctx, channelID)
	eff := st.Effective(now)
	if eff == BreakerHalf {
		if success {
			raw, _ := json.Marshal(BreakerState{State: BreakerClosed})
			_ = b.RDB.Set(ctx, breakerKey(channelID), raw, time.Hour).Err()
			_ = b.RDB.Del(ctx, statsKey(channelID), halfKey(channelID)).Err()
			return
		}
		until := now.Add(time.Duration(pol.OpenSeconds) * time.Second)
		raw, _ := json.Marshal(BreakerState{State: BreakerOpen, Until: until, Reason: "half-open probe failed"})
		_ = b.RDB.Set(ctx, breakerKey(channelID), raw, time.Duration(pol.OpenSeconds)*time.Second+time.Minute).Err()
		_ = b.RDB.Del(ctx, halfKey(channelID)).Err()
		return
	}
	if eff == BreakerOpen {
		return
	}
	win := time.Duration(pol.WindowSeconds) * time.Second
	sk := statsKey(channelID)
	req, _ := b.RDB.HIncrBy(ctx, sk, "req", 1).Result()
	var fail int64
	if !success {
		fail, _ = b.RDB.HIncrBy(ctx, sk, "fail", 1).Result()
	} else {
		fail, _ = b.RDB.HGet(ctx, sk, "fail").Int64()
	}
	_ = b.RDB.Expire(ctx, sk, win).Err()
	if int(req) >= pol.MinRequests {
		rate := float64(fail) / float64(req)
		if rate >= pol.FailRate {
			until := now.Add(time.Duration(pol.OpenSeconds) * time.Second)
			raw, _ := json.Marshal(BreakerState{
				State:  BreakerOpen,
				Until:  until,
				Reason: fmt.Sprintf("failure rate %.0f%%", rate*100),
			})
			_ = b.RDB.Set(ctx, breakerKey(channelID), raw, time.Duration(pol.OpenSeconds)*time.Second+time.Minute).Err()
			_ = b.RDB.Del(ctx, sk, halfKey(channelID)).Err()
		}
	}
}

func (b *RedisBook) NextRR(ctx context.Context, model string) int64 {
	if b == nil || b.RDB == nil {
		return time.Now().UnixNano()
	}
	n, err := b.RDB.Incr(ctx, wrrKey(model)).Result()
	if err != nil {
		return time.Now().UnixNano()
	}
	_ = b.RDB.Expire(ctx, wrrKey(model), 24*time.Hour).Err()
	return n
}
