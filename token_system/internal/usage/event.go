package usage

import (
	"encoding/json"
	"strings"
	"time"
)

const SchemaVersion = 1

// Event is the single request-level usage contract (phase 06).
// Kafka messages reuse these field names. Do not add cost_amount.
type Event struct {
	SchemaVersion    int             `json:"schema_version"`
	RequestID        string          `json:"request_id"`
	TenantID         int64           `json:"tenant_id"`
	TokenID          int64           `json:"token_id"`
	Model            string          `json:"model"`
	ChannelID        int64           `json:"channel_id"`
	PromptTokens     int64           `json:"prompt_tokens"`
	CompletionTokens int64           `json:"completion_tokens"`
	TotalTokens      int64           `json:"total_tokens"`
	ExtraUsage       json.RawMessage `json:"extra_usage,omitempty"`
	StatusCode       int             `json:"status_code"`
	LatencyMs        int64           `json:"latency_ms"`
	IsRetry          bool            `json:"is_retry"`
	SourceIP         string          `json:"source_ip,omitempty"`
	UsageIncomplete  bool            `json:"usage_incomplete"`
	SKUCode          string          `json:"sku_code,omitempty"`
	ResourceID       string          `json:"resource_id,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

// ExtraUsage is the reserved JSON shape. Cache / compute / storage / network
// keys exist but are left empty this phase.
type ExtraUsage struct {
	ReasoningTokens  *int64      `json:"reasoning_tokens"`
	ToolCallTokens   *int64      `json:"tool_call_tokens"`
	StepCount        *int64      `json:"step_count"`
	ToolCallCount    *int64      `json:"tool_call_count"`
	CacheWriteTokens *int64      `json:"cache_write_tokens"`
	CacheReadTokens  *int64      `json:"cache_read_tokens"`
	Quantity         *float64    `json:"quantity,omitempty"`
	ComputeUsage     any         `json:"compute_usage"`
	StorageUsage     any         `json:"storage_usage"`
	NetworkUsage     any         `json:"network_usage"`
	BillingMode      *string     `json:"billing_mode"`
	Media            *MediaUsage `json:"media,omitempty"`
	Steps            []UsageStep `json:"steps,omitempty"`
	DegradedTo       *string     `json:"degraded_to,omitempty"`
	// ResponseCache is "hit" or "coalesce". A real upstream call leaves it unset.
	ResponseCache *string `json:"response_cache,omitempty"`
}

const (
	ResponseCacheHit      = "hit"
	ResponseCacheCoalesce = "coalesce"
)

// UsageStep is one internal AI-layer model call attached to the parent request.
type UsageStep struct {
	Index            int    `json:"index"`
	Model            string `json:"model,omitempty"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	StepRequestID    string `json:"step_request_id,omitempty"`
	ToolName         string `json:"tool_name,omitempty"`
}

// MediaUsage is generated image, video, or speech quantity. It is not a money field.
type MediaUsage struct {
	Kind     string  `json:"kind"`
	Unit     string  `json:"unit"`
	Quantity float64 `json:"quantity"`
}

func ParseMedia(extra json.RawMessage) (MediaUsage, bool) {
	if len(extra) == 0 {
		return MediaUsage{}, false
	}
	var wrap struct {
		Media *MediaUsage `json:"media"`
	}
	if err := json.Unmarshal(extra, &wrap); err != nil || wrap.Media == nil {
		return MediaUsage{}, false
	}
	wrap.Media.Kind = strings.TrimSpace(wrap.Media.Kind)
	wrap.Media.Unit = strings.TrimSpace(wrap.Media.Unit)
	if wrap.Media.Unit == "" || wrap.Media.Quantity <= 0 {
		return MediaUsage{}, false
	}
	return *wrap.Media, true
}

// ComputeUsage is instance-level GPU occupancy (phase 10).
// gpu_seconds = gpu_count × elapsed seconds in this sample. Not a money field.
type ComputeUsage struct {
	InstanceID string  `json:"instance_id"`
	PoolID     int64   `json:"pool_id,omitempty"`
	GPUType    string  `json:"gpu_type,omitempty"`
	GPUCount   int     `json:"gpu_count"`
	GPUSeconds float64 `json:"gpu_seconds"`
	SampleFrom string  `json:"sample_from,omitempty"`
	SampleTo   string  `json:"sample_to,omitempty"`
}

func MarshalExtra(extra ExtraUsage) json.RawMessage {
	b, err := json.Marshal(extra)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

func ReservedExtra(reasoning *int64) json.RawMessage {
	return MarshalExtra(ExtraUsage{ReasoningTokens: reasoning})
}

func ExtraWithCompute(cu ComputeUsage) json.RawMessage {
	return MarshalExtra(ExtraUsage{ComputeUsage: cu})
}

func ParseComputeUsage(extra json.RawMessage) (ComputeUsage, bool) {
	if len(extra) == 0 {
		return ComputeUsage{}, false
	}
	var wrap struct {
		Compute *ComputeUsage `json:"compute_usage"`
	}
	if err := json.Unmarshal(extra, &wrap); err != nil || wrap.Compute == nil {
		return ComputeUsage{}, false
	}
	wrap.Compute.InstanceID = strings.TrimSpace(wrap.Compute.InstanceID)
	if wrap.Compute.InstanceID == "" {
		return ComputeUsage{}, false
	}
	return *wrap.Compute, true
}

func ParseQuantity(extra json.RawMessage) (float64, bool) {
	if len(extra) == 0 {
		return 0, false
	}
	var wrap struct {
		Quantity *float64 `json:"quantity"`
	}
	if err := json.Unmarshal(extra, &wrap); err != nil || wrap.Quantity == nil {
		return 0, false
	}
	if *wrap.Quantity <= 0 {
		return 0, false
	}
	return *wrap.Quantity, true
}

func (e *Event) Normalize() {
	if e == nil {
		return
	}
	if e.SchemaVersion == 0 {
		e.SchemaVersion = SchemaVersion
	}
	e.RequestID = strings.TrimSpace(e.RequestID)
	e.Model = strings.TrimSpace(e.Model)
	e.SKUCode = strings.TrimSpace(e.SKUCode)
	e.ResourceID = strings.TrimSpace(e.ResourceID)
	e.SourceIP = strings.TrimSpace(e.SourceIP)
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	} else {
		e.CreatedAt = e.CreatedAt.UTC()
	}
	e.AlignTokens()
}

// AlignTokens makes the stored total equal prompt + completion.
// A provider that reports only total_tokens is recorded entirely as prompt, so the quantity is billed and the total still matches the split.
func (e *Event) AlignTokens() {
	if e == nil {
		return
	}
	if e.PromptTokens < 0 {
		e.PromptTokens = 0
	}
	if e.CompletionTokens < 0 {
		e.CompletionTokens = 0
	}
	if e.TotalTokens < 0 {
		e.TotalTokens = 0
	}
	sum := e.PromptTokens + e.CompletionTokens
	if sum > 0 {
		e.TotalTokens = sum
		return
	}
	if e.TotalTokens > 0 {
		e.PromptTokens = e.TotalTokens
	}
}
