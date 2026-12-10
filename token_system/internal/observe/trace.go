package observe

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

type Span struct {
	Name       string            `json:"name"`
	At         string            `json:"at"`
	DurationMS int64             `json:"duration_ms"`
	Status     string            `json:"status,omitempty"`
	Attrs      map[string]string `json:"attrs,omitempty"`
}

type Tracer struct {
	RDB *redis.Client
	TTL time.Duration
	// Sink receives the same spans written to Redis. Tests use it when Redis is absent.
	Sink func(requestID string, spans []Span)
	// stepSink receives normalized AI steps. It does not replace the Redis write.
	stepSink func(parentID string, steps []Step)
}

func (t *Tracer) ttl() time.Duration {
	if t != nil && t.TTL > 0 {
		return t.TTL
	}
	return TraceTTL
}

func (t *Tracer) Record(ctx context.Context, requestID string, spans []Span) {
	if t == nil || requestID == "" || len(spans) == 0 {
		return
	}
	if t.Sink != nil {
		t.Sink(requestID, append([]Span(nil), spans...))
	}
	if t.RDB == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	raw, err := json.Marshal(spans)
	if err != nil {
		return
	}
	key := KeyTracePrefix + requestID
	pipe := t.RDB.Pipeline()
	pipe.Set(c, key, raw, t.ttl())
	_, _ = pipe.Exec(c)
}

func (t *Tracer) Get(ctx context.Context, requestID string) []Span {
	if t == nil || t.RDB == nil || requestID == "" {
		return nil
	}
	c, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	raw, err := t.RDB.Get(c, KeyTracePrefix+requestID).Bytes()
	if err != nil || len(raw) == 0 {
		return nil
	}
	var spans []Span
	if json.Unmarshal(raw, &spans) != nil {
		return nil
	}
	return spans
}
