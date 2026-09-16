package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	parentTTL = 30 * time.Minute
	stepTTL   = 30 * time.Minute
)

type ParentRec struct {
	TenantID int64 `json:"tenant_id"`
	TokenID  int64 `json:"token_id"`
}

type ParentBook interface {
	Put(ctx context.Context, requestID string, rec ParentRec) error
	Get(ctx context.Context, requestID string) (ParentRec, bool)
}

type StepSink interface {
	Append(ctx context.Context, parentID string, step UsageStep) error
	Load(ctx context.Context, parentID string) []UsageStep
}

type MemoryParents struct {
	mu sync.Mutex
	m  map[string]ParentRec
}

func NewMemoryParents() *MemoryParents {
	return &MemoryParents{m: map[string]ParentRec{}}
}

func (p *MemoryParents) Put(_ context.Context, requestID string, rec ParentRec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.m[requestID] = rec
	return nil
}

func (p *MemoryParents) Get(_ context.Context, requestID string) (ParentRec, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	rec, ok := p.m[requestID]
	return rec, ok
}

type MemorySteps struct {
	mu sync.Mutex
	m  map[string][]UsageStep
}

func NewMemorySteps() *MemorySteps {
	return &MemorySteps{m: map[string][]UsageStep{}}
}

func (s *MemorySteps) Append(_ context.Context, parentID string, step UsageStep) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[parentID] = append(s.m[parentID], step)
	return nil
}

func (s *MemorySteps) Load(_ context.Context, parentID string) []UsageStep {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]UsageStep, len(s.m[parentID]))
	copy(out, s.m[parentID])
	return out
}

type RedisParents struct {
	RDB *redis.Client
}

func parentKey(id string) string { return "gw:parent:" + id }

func (p *RedisParents) Put(ctx context.Context, requestID string, rec ParentRec) error {
	if p == nil || p.RDB == nil || requestID == "" {
		return nil
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return p.RDB.Set(ctx, parentKey(requestID), raw, parentTTL).Err()
}

func (p *RedisParents) Get(ctx context.Context, requestID string) (ParentRec, bool) {
	if p == nil || p.RDB == nil || requestID == "" {
		return ParentRec{}, false
	}
	raw, err := p.RDB.Get(ctx, parentKey(requestID)).Bytes()
	if err != nil {
		return ParentRec{}, false
	}
	var rec ParentRec
	if err := json.Unmarshal(raw, &rec); err != nil || rec.TenantID == 0 {
		return ParentRec{}, false
	}
	return rec, true
}

type RedisSteps struct {
	RDB *redis.Client
}

func stepKey(id string) string { return "gw:steps:" + id }

func (s *RedisSteps) Append(ctx context.Context, parentID string, step UsageStep) error {
	if s == nil || s.RDB == nil || parentID == "" {
		return nil
	}
	raw, err := json.Marshal(step)
	if err != nil {
		return err
	}
	pipe := s.RDB.TxPipeline()
	pipe.RPush(ctx, stepKey(parentID), raw)
	pipe.Expire(ctx, stepKey(parentID), stepTTL)
	_, err = pipe.Exec(ctx)
	return err
}

func (s *RedisSteps) Load(ctx context.Context, parentID string) []UsageStep {
	if s == nil || s.RDB == nil || parentID == "" {
		return nil
	}
	raws, err := s.RDB.LRange(ctx, stepKey(parentID), 0, -1).Result()
	if err != nil {
		return nil
	}
	out := make([]UsageStep, 0, len(raws))
	for i, raw := range raws {
		var st UsageStep
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			continue
		}
		if st.Index == 0 {
			st.Index = i + 1
		}
		out = append(out, st)
	}
	return out
}

func ParseTenantHeader(v string) int64 {
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

func StepIndexOf(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

func FormatInternalAuth(key string) string {
	return fmt.Sprintf("internal:%s", key)
}
