package safety

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	hitLogKey   = "safety:hit:log"
	hitCountKey = "safety:hit:count"
	hitRetain   = 200
)

type Hit struct {
	RequestID string `json:"request_id"`
	TenantID  int64  `json:"tenant_id"`
	RuleID    int64  `json:"rule_id"`
	Action    string `json:"action"`
	Kind      string `json:"kind"`
	Output    bool   `json:"output"`
	At        string `json:"at"`
}

type HitView struct {
	RequestID string `json:"request_id"`
	TenantID  int64  `json:"tenant_id"`
	RuleID    int64  `json:"rule_id"`
	Action    string `json:"action"`
	Kind      string `json:"kind"`
	Output    bool   `json:"output"`
	Count     int64  `json:"count"`
	At        string `json:"at"`
}

type HitSink interface {
	Record(h Hit)
}

type HitStore interface {
	HitSink
	Recent(tenantID int64, limit int) ([]HitView, error)
}

type RedisHits struct {
	RDB *redis.Client
}

func NewRedisHits(rdb *redis.Client) *RedisHits {
	if rdb == nil {
		return nil
	}
	return &RedisHits{RDB: rdb}
}

func (r *RedisHits) Record(h Hit) {
	if r == nil || r.RDB == nil {
		return
	}
	if h.At == "" {
		h.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	raw, err := json.Marshal(h)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	pipe := r.RDB.Pipeline()
	if h.RuleID > 0 {
		pipe.HIncrBy(ctx, hitCountKey, strconv.FormatInt(h.RuleID, 10), 1)
	}
	pipe.LPush(ctx, hitLogKey, raw)
	pipe.LTrim(ctx, hitLogKey, 0, hitRetain-1)
	_, _ = pipe.Exec(ctx)
}

func (r *RedisHits) Recent(tenantID int64, limit int) ([]HitView, error) {
	if r == nil || r.RDB == nil {
		return []HitView{}, nil
	}
	if limit <= 0 || limit > hitRetain {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	raws, err := r.RDB.LRange(ctx, hitLogKey, 0, int64(hitRetain-1)).Result()
	if err != nil && err != redis.Nil {
		return nil, err
	}
	counts, _ := r.RDB.HGetAll(ctx, hitCountKey).Result()
	out := make([]HitView, 0, limit)
	for _, raw := range raws {
		var h Hit
		if json.Unmarshal([]byte(raw), &h) != nil {
			continue
		}
		if tenantID > 0 && h.TenantID != tenantID {
			continue
		}
		view := HitView{
			RequestID: h.RequestID,
			TenantID:  h.TenantID,
			RuleID:    h.RuleID,
			Action:    h.Action,
			Kind:      h.Kind,
			Output:    h.Output,
			At:        h.At,
		}
		if h.RuleID > 0 {
			view.Count, _ = strconv.ParseInt(counts[strconv.FormatInt(h.RuleID, 10)], 10, 64)
		}
		out = append(out, view)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

type MemoryHits struct {
	items []Hit
}

func (m *MemoryHits) Record(h Hit) {
	if m == nil {
		return
	}
	if h.At == "" {
		h.At = time.Now().UTC().Format(time.RFC3339Nano)
	}
	m.items = append([]Hit{h}, m.items...)
	if len(m.items) > hitRetain {
		m.items = m.items[:hitRetain]
	}
}

func (m *MemoryHits) Recent(tenantID int64, limit int) ([]HitView, error) {
	if m == nil {
		return []HitView{}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	counts := map[int64]int64{}
	for _, h := range m.items {
		counts[h.RuleID]++
	}
	out := make([]HitView, 0, limit)
	for _, h := range m.items {
		if tenantID > 0 && h.TenantID != tenantID {
			continue
		}
		out = append(out, HitView{
			RequestID: h.RequestID, TenantID: h.TenantID, RuleID: h.RuleID,
			Action: h.Action, Kind: h.Kind, Output: h.Output, Count: counts[h.RuleID], At: h.At,
		})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}
