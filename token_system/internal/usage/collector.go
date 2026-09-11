package usage

import (
	"context"
	"log"
	"strings"
	"time"

	"token_system/internal/admission"
	"token_system/internal/snapshot"
)

const successStatus = 200

// CompleteInfo is filled by Forward after the client has the response.
// Collector owns JSON/SSE parsing — Forward must not extract usage itself.
type CompleteInfo struct {
	RequestID       string
	TenantID        int64
	TokenID         int64
	Model           string
	ChannelID       int64
	StatusCode      int
	LatencyMs       int64
	IsRetry         bool
	SourceIP        string
	Body            []byte
	ContentType     string
	Stream          bool
	EstimatedTokens int64
	RateWindow      string
	CreatedAt       time.Time
}

type Collector struct {
	Emitter  Emitter
	Stack    *admission.Stack
	Snapshot func() *snapshot.Snapshot
	Now      func() time.Time
}

func NewCollector(em Emitter) *Collector {
	return &Collector{Emitter: em}
}

func (c *Collector) OnComplete(info CompleteInfo) {
	if c == nil {
		return
	}
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("usage collector panic: %v", rec)
		}
	}()
	if info.StatusCode != successStatus || info.IsRetry {
		return
	}
	if strings.TrimSpace(info.RequestID) == "" {
		return
	}

	stream := info.Stream || looksLikeStream(info.ContentType, info.Body)
	got := parseUsage(info.Body, stream)

	ev := Event{
		SchemaVersion:   SchemaVersion,
		RequestID:       info.RequestID,
		TenantID:        info.TenantID,
		TokenID:         info.TokenID,
		Model:           info.Model,
		ChannelID:       info.ChannelID,
		StatusCode:      info.StatusCode,
		LatencyMs:       info.LatencyMs,
		IsRetry:         false,
		SourceIP:        truncateIP(info.SourceIP),
		UsageIncomplete: !got.Found,
		CreatedAt:       info.CreatedAt,
	}
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = c.now().UTC()
	} else {
		ev.CreatedAt = ev.CreatedAt.UTC()
	}
	if got.Found {
		ev.PromptTokens = got.PromptTokens
		ev.CompletionTokens = got.CompletionTokens
		ev.TotalTokens = got.TotalTokens
	}
	ev.ExtraUsage = ReservedExtra(got.ReasoningTokens)

	if c.Emitter != nil {
		if err := c.Emitter.Emit(context.Background(), ev); err != nil {
			log.Printf("usage emit: %v request_id=%s", err, ev.RequestID)
		}
	}

	if !ev.UsageIncomplete {
		c.reconcileTPM(info, ev.TotalTokens)
	}
}

func (c *Collector) reconcileTPM(info CompleteInfo, actual int64) {
	if c.Stack == nil {
		return
	}
	var snap *snapshot.Snapshot
	if c.Snapshot != nil {
		snap = c.Snapshot()
	}
	c.Stack.ReconcileTPM(context.Background(), snap, admission.Dims{
		TenantID: info.TenantID,
		TokenID:  info.TokenID,
		Tokens:   actual,
	}, info.EstimatedTokens, actual, info.RateWindow)
}

func (c *Collector) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func truncateIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if len(ip) > 64 {
		return ip[:64]
	}
	return ip
}
