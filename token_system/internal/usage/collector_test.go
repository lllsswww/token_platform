package usage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCollectorRecordsSuccess(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.Now = func() time.Time { return time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC) }
	col.OnComplete(CompleteInfo{
		RequestID:  "req-1",
		TenantID:   2,
		TokenID:    3,
		Model:      "demo-model",
		ChannelID:  7,
		StatusCode: 200,
		LatencyMs:  42,
		Body:       []byte(`{"usage":{"prompt_tokens":5,"completion_tokens":9,"total_tokens":14}}`),
		CreatedAt:  time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC),
	})
	ev, ok := mem.Last()
	if !ok {
		t.Fatal("expected event")
	}
	if ev.RequestID != "req-1" || ev.TenantID != 2 || ev.TokenID != 3 || ev.ChannelID != 7 {
		t.Fatalf("%+v", ev)
	}
	if ev.Model != "demo-model" || ev.PromptTokens != 5 || ev.TotalTokens != 14 || ev.UsageIncomplete {
		t.Fatalf("%+v", ev)
	}
	if ev.SchemaVersion != SchemaVersion {
		t.Fatalf("schema_version=%d", ev.SchemaVersion)
	}
	if ev.CreatedAt.Location() != time.UTC {
		t.Fatalf("want UTC, got %s", ev.CreatedAt.Location())
	}
}

func TestCollectorEmitsNon200SkipsRetry(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{RequestID: "a", StatusCode: 502, Body: []byte(`{"usage":{"total_tokens":1}}`)})
	col.OnComplete(CompleteInfo{RequestID: "b", StatusCode: 200, IsRetry: true, Body: []byte(`{"usage":{"total_tokens":1}}`)})
	if mem.Len() != 1 {
		t.Fatalf("len=%d", mem.Len())
	}
	ev, ok := mem.Last()
	if !ok || ev.RequestID != "a" || ev.StatusCode != 502 || ev.TotalTokens != 1 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}

func TestCollectorMissingUsageMarkedIncomplete(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{
		RequestID:  "req-2",
		StatusCode: 200,
		Body:       []byte(`{"id":"chatcmpl-1"}`),
	})
	ev, ok := mem.Last()
	if !ok {
		t.Fatal("expected event")
	}
	if !ev.UsageIncomplete || ev.TotalTokens != 0 || ev.PromptTokens != 0 {
		t.Fatalf("%+v", ev)
	}
}

func TestCollectorSSEUsesFinalUsage(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{
		RequestID:   "sse-1",
		StatusCode:  200,
		Stream:      true,
		ContentType: "text/event-stream",
		Body:        []byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: {\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":1,\"total_tokens\":4}}\n\ndata: [DONE]\n"),
	})
	ev, ok := mem.Last()
	if !ok || ev.TotalTokens != 4 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}

func TestCollectorDuplicateRequestIDIgnored(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	info := CompleteInfo{RequestID: "dup", StatusCode: 200, Body: []byte(`{"usage":{"total_tokens":1}}`)}
	col.OnComplete(info)
	col.OnComplete(info)
	if mem.Len() != 1 {
		t.Fatalf("len=%d", mem.Len())
	}
}

func TestCollectorEmitErrorDoesNotPanic(t *testing.T) {
	mem := NewMemoryEmitter()
	mem.Err = errors.New("db down")
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{RequestID: "x", StatusCode: 200, Body: []byte(`{"usage":{"total_tokens":1}}`)})
}

func TestCollectorInternalStepDoesNotEmit(t *testing.T) {
	mem := NewMemoryEmitter()
	steps := NewMemorySteps()
	col := NewCollector(mem)
	col.Steps = steps
	col.OnComplete(CompleteInfo{
		RequestID:       "child-1",
		ParentRequestID: "parent-1",
		InternalStep:    true,
		StatusCode:      200,
		Model:           "demo-gpu",
		Body:            []byte(`{"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`),
	})
	if mem.Len() != 0 {
		t.Fatalf("internal step must not emit, got %d", mem.Len())
	}
	got := steps.Load(context.Background(), "parent-1")
	if len(got) != 1 || got[0].TotalTokens != 8 || got[0].StepRequestID != "child-1" {
		t.Fatalf("%+v", got)
	}
}

func TestCollectorInternalStepAppendsOnNon200(t *testing.T) {
	mem := NewMemoryEmitter()
	steps := NewMemorySteps()
	col := NewCollector(mem)
	col.Steps = steps
	col.OnComplete(CompleteInfo{
		RequestID:       "child-fail",
		ParentRequestID: "parent-fail",
		InternalStep:    true,
		StatusCode:      502,
		Model:           "demo-gpu",
		Body:            []byte(`{"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`),
	})
	if mem.Len() != 0 {
		t.Fatalf("internal step must not emit, got %d", mem.Len())
	}
	got := steps.Load(context.Background(), "parent-fail")
	if len(got) != 1 || got[0].TotalTokens != 3 {
		t.Fatalf("non-200 internal step must still Append, got %+v", got)
	}
}

func TestCollectorParentMergesSteps(t *testing.T) {
	mem := NewMemoryEmitter()
	steps := NewMemorySteps()
	_ = steps.Append(context.Background(), "parent-2", UsageStep{Index: 1, PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10, Model: "demo-gpu"})
	col := NewCollector(mem)
	col.Steps = steps
	col.OnComplete(CompleteInfo{
		RequestID:  "parent-2",
		StatusCode: 200,
		Model:      "kb-qa",
		Body:       []byte(`{"usage":{"prompt_tokens":4,"completion_tokens":6,"total_tokens":10},"step_count":1}`),
	})
	ev, ok := mem.Last()
	if !ok || ev.RequestID != "parent-2" || ev.TotalTokens != 10 {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if !strings.Contains(string(ev.ExtraUsage), `"step_count":1`) {
		t.Fatalf("extra=%s", ev.ExtraUsage)
	}
	if !strings.Contains(string(ev.ExtraUsage), `"steps"`) {
		t.Fatalf("steps missing: %s", ev.ExtraUsage)
	}
	if mem.Len() != 1 {
		t.Fatalf("parent must emit exactly once, got %d", mem.Len())
	}
}

func TestCollectorKeepsCacheSubset(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{
		RequestID:  "cache-1",
		StatusCode: 200,
		Body:       []byte(`{"usage":{"prompt_tokens":100,"completion_tokens":8,"total_tokens":108,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens_details":{"reasoning_tokens":2}}}`),
	})
	ev, ok := mem.Last()
	if !ok || ev.PromptTokens != 100 || ev.TotalTokens != 108 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if !strings.Contains(string(ev.ExtraUsage), `"cache_read_tokens":30`) || !strings.Contains(string(ev.ExtraUsage), `"reasoning_tokens":2`) {
		t.Fatalf("extra=%s", ev.ExtraUsage)
	}
}

func TestCollectorReplaysStoredUsage(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	reasoning := int64(2)
	col.OnComplete(CompleteInfo{
		RequestID:        "hit-1",
		StatusCode:       200,
		UseStoredUsage:   true,
		StoredPrompt:     4,
		StoredCompletion: 6,
		StoredTotal:      10,
		StoredCacheRead:  1,
		StoredReasoning:  &reasoning,
		ResponseCache:    ResponseCacheHit,
		Body:             []byte(`{"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`),
	})
	ev, ok := mem.Last()
	if !ok || ev.PromptTokens != 4 || ev.CompletionTokens != 6 || ev.TotalTokens != 10 {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if !strings.Contains(string(ev.ExtraUsage), `"response_cache":"hit"`) || !strings.Contains(string(ev.ExtraUsage), `"cache_read_tokens":1`) {
		t.Fatalf("extra=%s", ev.ExtraUsage)
	}
	col.OnComplete(CompleteInfo{
		RequestID:     "co-1",
		StatusCode:    200,
		ResponseCache: ResponseCacheCoalesce,
		Body:          []byte(`{"usage":{"prompt_tokens":4,"completion_tokens":6,"total_tokens":10}}`),
	})
	ev, _ = mem.Last()
	if ev.PromptTokens != 4 || !strings.Contains(string(ev.ExtraUsage), `"response_cache":"coalesce"`) {
		t.Fatalf("%+v extra=%s", ev, ev.ExtraUsage)
	}
	col.OnComplete(CompleteInfo{
		RequestID:  "miss-1",
		StatusCode: 200,
		Body:       []byte(`{"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`),
	})
	ev, _ = mem.Last()
	if strings.Contains(string(ev.ExtraUsage), "response_cache") {
		t.Fatalf("miss wrote response_cache: %s", ev.ExtraUsage)
	}
}

func TestCollectorRecordsDegradedModel(t *testing.T) {
	mem := NewMemoryEmitter()
	col := NewCollector(mem)
	col.OnComplete(CompleteInfo{
		RequestID:  "deg-1",
		StatusCode: 200,
		Model:      "big-model",
		ChannelID:  9,
		DegradedTo: "cheap-model",
		Body:       []byte(`{"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`),
	})
	ev, ok := mem.Last()
	if !ok || ev.Model != "big-model" || ev.ChannelID != 9 {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
	if !strings.Contains(string(ev.ExtraUsage), `"degraded_to":"cheap-model"`) {
		t.Fatalf("extra=%s", ev.ExtraUsage)
	}
}

func TestCollectorParentMergesStepsOnFailure(t *testing.T) {
	mem := NewMemoryEmitter()
	steps := NewMemorySteps()
	_ = steps.Append(context.Background(), "parent-502", UsageStep{Index: 1, PromptTokens: 4, CompletionTokens: 6, TotalTokens: 10, Model: "demo-gpu"})
	col := NewCollector(mem)
	col.Steps = steps
	col.OnComplete(CompleteInfo{
		RequestID:  "parent-502",
		StatusCode: 502,
		Model:      "kb-qa",
		Body:       []byte(`{"error":"upstream"}`),
	})
	ev, ok := mem.Last()
	if !ok || ev.RequestID != "parent-502" || ev.StatusCode != 502 || ev.TotalTokens != 10 || ev.UsageIncomplete {
		t.Fatalf("%+v ok=%v", ev, ok)
	}
}
