package metering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/redis/go-redis/v9"
)

var ErrInvalid = errors.New("invalid usage event")

type Sink interface {
	CollectEvent(ctx context.Context, ev usage.Event) (inserted bool, err error)
	InsertDeadLetter(ctx context.Context, row store.DeadLetter) (int64, error)
}

type Processor struct {
	Sink    Sink
	RDB     *redis.Client
	DLT     usage.Emitter
	Settled usage.Emitter
	Now     func() time.Time
}

func (p *Processor) Handle(ctx context.Context, ev usage.Event, attempts int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Normalize()
	if err := Validate(ev); err != nil {
		_ = p.deadLetter(ctx, ev, err, attempts)
		return nil
	}
	if err := p.claim(ctx, ev.RequestID); err != nil {
		log.Printf("metering redis claim: %v request_id=%s", err, ev.RequestID)
	}
	inserted, err := p.Sink.CollectEvent(ctx, ev)
	if err != nil {
		p.release(ctx, ev.RequestID)
		return err
	}
	p.touchStats(ctx, ev)
	if !inserted {
		log.Printf("metering duplicate request_id=%s", ev.RequestID)
		return nil
	}
	if p.Settled != nil && !IsComputeReport(ev) {
		if err := p.Settled.Emit(ctx, ev); err != nil {
			log.Printf("metering settled emit: %v request_id=%s", err, ev.RequestID)
		}
	}
	return nil
}

func Validate(ev usage.Event) error {
	if ev.RequestID == "" {
		return fmt.Errorf("%w: request_id", ErrInvalid)
	}
	if ev.Model == "" {
		return fmt.Errorf("%w: model", ErrInvalid)
	}
	if ev.SchemaVersion > usage.SchemaVersion {
		return fmt.Errorf("%w: schema_version %d", ErrInvalid, ev.SchemaVersion)
	}
	if _, ok := usage.ParseComputeUsage(ev.ExtraUsage); ok {
		return nil
	}
	if ev.TenantID <= 0 {
		return fmt.Errorf("%w: tenant_id", ErrInvalid)
	}
	if ev.PromptTokens < 0 || ev.CompletionTokens < 0 || ev.TotalTokens < 0 {
		return fmt.Errorf("%w: negative tokens", ErrInvalid)
	}
	sum := ev.PromptTokens + ev.CompletionTokens
	if sum > 0 && ev.TotalTokens != sum {
		return fmt.Errorf("%w: token total", ErrInvalid)
	}
	return nil
}

func IsComputeReport(ev usage.Event) bool {
	_, ok := usage.ParseComputeUsage(ev.ExtraUsage)
	return ok
}

func (p *Processor) Fail(ctx context.Context, ev usage.Event, err error, attempts int) {
	_ = p.deadLetter(ctx, ev, err, attempts)
}

func (p *Processor) deadLetter(ctx context.Context, ev usage.Event, cause error, attempts int) error {
	msg := "unknown error"
	if cause != nil {
		msg = cause.Error()
	}
	payload, _ := json.Marshal(ev)
	if p.Sink != nil {
		if _, err := p.Sink.InsertDeadLetter(ctx, store.DeadLetter{
			RequestID:    ev.RequestID,
			TenantID:     ev.TenantID,
			Payload:      payload,
			ErrorMessage: msg,
			RetryCount:   attempts,
		}); err != nil {
			log.Printf("metering dlt table: %v request_id=%s", err, ev.RequestID)
		}
	}
	if p.DLT != nil && len(payload) > 0 {
		if err := p.DLT.Emit(ctx, ev); err != nil {
			log.Printf("metering dlt topic: %v request_id=%s", err, ev.RequestID)
		}
	}
	log.Printf("metering dead-letter request_id=%s attempts=%d err=%s", ev.RequestID, attempts, msg)
	return nil
}

func (p *Processor) claim(ctx context.Context, requestID string) error {
	if p == nil || p.RDB == nil || requestID == "" {
		return nil
	}
	return p.RDB.SetNX(ctx, usage.ProcessedKeyPrefix+requestID, 1, 24*time.Hour).Err()
}

func (p *Processor) release(ctx context.Context, requestID string) {
	if p == nil || p.RDB == nil || requestID == "" {
		return
	}
	_ = p.RDB.Del(ctx, usage.ProcessedKeyPrefix+requestID).Err()
}

func (p *Processor) touchStats(ctx context.Context, ev usage.Event) {
	if p == nil || p.RDB == nil {
		return
	}
	now := time.Now().UTC()
	if p.Now != nil {
		now = p.Now().UTC()
	}
	pipe := p.RDB.Pipeline()
	pipe.Set(ctx, usage.LastConsumeKey, now.Format(time.RFC3339Nano), 7*24*time.Hour)
	item, _ := json.Marshal(map[string]any{
		"request_id":   ev.RequestID,
		"tenant_id":    ev.TenantID,
		"model":        ev.Model,
		"channel_id":   ev.ChannelID,
		"total_tokens": ev.TotalTokens,
		"consumed_at":  now.Format(time.RFC3339Nano),
	})
	pipe.LPush(ctx, usage.RecentConsumeKey, string(item))
	pipe.LTrim(ctx, usage.RecentConsumeKey, 0, 19)
	_, _ = pipe.Exec(ctx)
}

func DecodeEvent(raw []byte) (usage.Event, error) {
	var ev usage.Event
	if err := json.Unmarshal(raw, &ev); err != nil {
		return usage.Event{}, fmt.Errorf("%w: json", ErrInvalid)
	}
	ev.Normalize()
	return ev, nil
}

func RecentFromRedis(ctx context.Context, rdb *redis.Client) []json.RawMessage {
	if rdb == nil {
		return nil
	}
	vals, err := rdb.LRange(ctx, usage.RecentConsumeKey, 0, 19).Result()
	if err != nil {
		return nil
	}
	out := make([]json.RawMessage, 0, len(vals))
	for _, v := range vals {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		out = append(out, json.RawMessage(v))
	}
	return out
}

func LastConsumeAt(ctx context.Context, rdb *redis.Client) string {
	if rdb == nil {
		return ""
	}
	v, err := rdb.Get(ctx, usage.LastConsumeKey).Result()
	if err != nil {
		return ""
	}
	return v
}
