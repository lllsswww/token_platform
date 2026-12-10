package observe

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"
	"unicode"
)

const (
	StepRetrieve   = "retrieve"
	StepGeneration = "generation"
	StepTool       = "tool"
	StepGuardrail  = "guardrail"

	maxCitationIDs = 20
	maxStepSummary = 240
)

// Step is one AI-process step stored under trace:steps:<parent>.
// It never carries prompt text, answers beyond the summary already returned
// to the caller, hit words, or secrets.
type Step struct {
	Index                int      `json:"index"`
	Type                 string   `json:"type"`
	DurationMS           int64    `json:"duration_ms,omitempty"`
	Status               string   `json:"status,omitempty"`
	Model                string   `json:"model,omitempty"`
	Tool                 string   `json:"tool,omitempty"`
	Tokens               int64    `json:"tokens,omitempty"`
	ChannelID            string   `json:"channel_id,omitempty"`
	ParentRequestID      string   `json:"parent_request_id,omitempty"`
	RequestID            string   `json:"request_id,omitempty"`
	RuleID               string   `json:"rule_id,omitempty"`
	Checker              string   `json:"checker,omitempty"`
	PromptVersionID      int64    `json:"prompt_version_id,omitempty"`
	Summary              string   `json:"summary,omitempty"`
	HitCount             int      `json:"hit_count,omitempty"`
	CitationIDs          []string `json:"citation_ids,omitempty"`
	StudioConversationID string   `json:"studio_conversation_id,omitempty"`
	TenantID             int64    `json:"tenant_id,omitempty"`
	ReviewError          string   `json:"review_error,omitempty"`
}

// StepSink, when set, receives the normalized steps. Tests use it without Redis.
func (t *Tracer) SetStepSink(fn func(parentID string, steps []Step)) {
	if t == nil {
		return
	}
	t.stepSink = fn
}

func (t *Tracer) RecordSteps(ctx context.Context, parentID string, steps []Step) {
	if t == nil || parentID == "" || len(steps) == 0 {
		return
	}
	steps = normalizeSteps(parentID, steps)
	if len(steps) == 0 {
		return
	}
	if t.stepSink != nil {
		t.stepSink(parentID, append([]Step(nil), steps...))
	}
	if t.RDB == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	raw, err := json.Marshal(steps)
	if err != nil {
		return
	}
	if err := t.RDB.Set(c, KeyTraceStepsPrefix+parentID, raw, t.ttl()).Err(); err != nil {
		logStepWrite(err)
	}
}

func (t *Tracer) GetSteps(ctx context.Context, parentID string) []Step {
	if t == nil || t.RDB == nil || parentID == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	raw, err := t.RDB.Get(c, KeyTraceStepsPrefix+parentID).Bytes()
	if err != nil || len(raw) == 0 {
		return nil
	}
	var steps []Step
	if json.Unmarshal(raw, &steps) != nil {
		return nil
	}
	return normalizeSteps(parentID, steps)
}

// StepTenant is the tenant stamped on the steps, or 0 when none of them carry one.
func StepTenant(steps []Step) int64 {
	for _, st := range steps {
		if st.TenantID > 0 {
			return st.TenantID
		}
	}
	return 0
}

func normalizeSteps(parentID string, steps []Step) []Step {
	out := make([]Step, 0, len(steps))
	for _, st := range steps {
		if st.Type == "model" {
			st.Type = StepGeneration
		}
		switch st.Type {
		case StepRetrieve, StepGeneration, StepTool, StepGuardrail:
		default:
			continue
		}
		st.ParentRequestID = parentID
		if st.TenantID < 0 {
			st.TenantID = 0
		}
		if st.TenantID == 0 || !validStudioID(st.StudioConversationID) {
			st.StudioConversationID = ""
		}
		st.Model = clipToken(st.Model, 128)
		st.Tool = clipToken(st.Tool, 128)
		st.ChannelID = clipToken(st.ChannelID, 32)
		st.RequestID = clipToken(st.RequestID, 128)
		st.RuleID = clipToken(st.RuleID, 64)
		switch st.Checker {
		case "", "keyword", "regex", "model_review":
		default:
			st.Checker = ""
		}
		if st.ReviewError != "" && st.ReviewError != "unavailable" {
			st.ReviewError = ""
		}
		if st.Type == StepGuardrail {
			st.Summary = ""
			switch st.Status {
			case "pass", "block", "replace", "alert":
			default:
				st.Status = ""
			}
		} else {
			st.RuleID = ""
			st.Checker = ""
			st.ReviewError = ""
			st.Summary = clipRunes(st.Summary, maxStepSummary)
		}
		if st.Type != StepRetrieve {
			st.HitCount = 0
			st.CitationIDs = nil
		} else {
			st.Summary = ""
			if st.HitCount < 0 {
				st.HitCount = 0
			}
			st.CitationIDs = capCitations(st.CitationIDs)
		}
		if st.Type != StepGeneration {
			st.PromptVersionID = 0
			st.Model = ""
			st.ChannelID = ""
			st.RequestID = ""
		}
		if st.Type != StepGeneration && st.Type != StepTool {
			st.Tokens = 0
		}
		if st.Type != StepTool {
			st.Tool = ""
		}
		if st.DurationMS < 0 {
			st.DurationMS = 0
		}
		if st.Tokens < 0 {
			st.Tokens = 0
		}
		out = append(out, st)
	}
	return out
}

func capCitations(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(ids), maxCitationIDs))
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = clipToken(id, 64)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
		if len(out) == maxCitationIDs {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func clipRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}

func clipToken(s string, n int) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if len(out) == n {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' || r == ':' || r == '/' {
			out = append(out, r)
		}
	}
	return string(out)
}

func validStudioID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

var stepLogGate struct {
	mu   sync.Mutex
	last time.Time
}

func logStepWrite(err error) {
	if err == nil {
		return
	}
	stepLogGate.mu.Lock()
	defer stepLogGate.mu.Unlock()
	if !stepLogGate.last.IsZero() && time.Since(stepLogGate.last) < 10*time.Second {
		return
	}
	stepLogGate.last = time.Now()
	log.Printf("trace steps: %v", err)
}
