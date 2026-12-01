package usage

import (
	"context"
	"log"
	"strings"
	"time"

	"token_system/internal/admission"
	"token_system/internal/snapshot"
)

// CompleteInfo is filled by Forward after the client has the response.
// Collector owns JSON/SSE parsing — Forward must not extract usage itself.
type CompleteInfo struct {
	RequestID        string
	TenantID         int64
	TokenID          int64
	Model            string
	ChannelID        int64
	StatusCode       int
	LatencyMs        int64
	IsRetry          bool
	SourceIP         string
	Body             []byte
	ContentType      string
	Stream           bool
	EstimatedTokens  int64
	RateWindow       string
	DegradedTo       string
	UserID           int64
	API              string
	CreatedAt        time.Time
	InternalStep     bool
	ParentRequestID  string
	Media            *MediaUsage
	ResponseCache    string
	UseStoredUsage   bool
	StoredPrompt     int64
	StoredCompletion int64
	StoredTotal      int64
	StoredCacheRead  int64
	StoredCacheWrite int64
	StoredReasoning  *int64
}

type Collector struct {
	Emitter  Emitter
	Stack    *admission.Stack
	Snapshot func() *snapshot.Snapshot
	Now      func() time.Time
	Steps    StepSink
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
	if info.IsRetry {
		return
	}
	if strings.TrimSpace(info.RequestID) == "" {
		return
	}

	stream := info.Stream || looksLikeStream(info.ContentType, info.Body)
	got := parseUsage(info.Body, stream)
	if info.UseStoredUsage {
		got = extracted{
			PromptTokens:     info.StoredPrompt,
			CompletionTokens: info.StoredCompletion,
			TotalTokens:      info.StoredTotal,
			CacheReadTokens:  info.StoredCacheRead,
			CacheWriteTokens: info.StoredCacheWrite,
			ReasoningTokens:  info.StoredReasoning,
			Found:            true,
		}
	}

	if info.InternalStep {
		parent := strings.TrimSpace(info.ParentRequestID)
		if parent == "" || c.Steps == nil {
			return
		}
		step := UsageStep{
			Model:            info.Model,
			PromptTokens:     got.PromptTokens,
			CompletionTokens: got.CompletionTokens,
			TotalTokens:      got.TotalTokens,
			StepRequestID:    info.RequestID,
		}
		if !got.Found {
			step.TotalTokens = 0
		}
		if err := c.Steps.Append(context.Background(), parent, step); err != nil {
			log.Printf("usage step append: %v parent=%s", err, parent)
		}
		return
	}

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
	if info.Media != nil && info.Media.Quantity > 0 && strings.TrimSpace(info.Media.Unit) != "" {
		ev.UsageIncomplete = false
	}
	steps := []UsageStep{}
	if c.Steps != nil {
		steps = c.Steps.Load(context.Background(), info.RequestID)
	}
	if !got.Found && len(steps) > 0 {
		for _, st := range steps {
			ev.PromptTokens += st.PromptTokens
			ev.CompletionTokens += st.CompletionTokens
			ev.TotalTokens += st.TotalTokens
		}
		ev.UsageIncomplete = false
	}
	ev.AlignTokens()
	extra := ExtraUsage{ReasoningTokens: got.ReasoningTokens, Steps: steps, Media: info.Media}
	if degraded := strings.TrimSpace(info.DegradedTo); degraded != "" {
		extra.DegradedTo = &degraded
	}
	switch info.ResponseCache {
	case ResponseCacheHit, ResponseCacheCoalesce:
		v := info.ResponseCache
		extra.ResponseCache = &v
	}
	if got.CacheReadTokens > 0 {
		v := got.CacheReadTokens
		extra.CacheReadTokens = &v
	}
	if got.CacheWriteTokens > 0 {
		v := got.CacheWriteTokens
		extra.CacheWriteTokens = &v
	}
	if n := int64(len(steps)); n > 0 {
		extra.StepCount = &n
		var tools int64
		for _, st := range steps {
			if strings.TrimSpace(st.ToolName) != "" {
				tools++
			}
		}
		if meta := parseAIMeta(info.Body, stream); meta.ToolCallCount > 0 {
			tools = meta.ToolCallCount
		}
		if tools > 0 {
			extra.ToolCallCount = &tools
		}
	} else if meta := parseAIMeta(info.Body, stream); meta.StepCount > 0 {
		sc := meta.StepCount
		extra.StepCount = &sc
		if meta.ToolCallCount > 0 {
			tc := meta.ToolCallCount
			extra.ToolCallCount = &tc
		}
	}
	ev.ExtraUsage = MarshalExtra(extra)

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
		UserID:   info.UserID,
		Model:    info.Model,
		API:      info.API,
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
