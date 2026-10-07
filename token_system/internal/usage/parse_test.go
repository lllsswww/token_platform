package usage

import (
	"strings"
	"testing"
)

func TestParseJSONUsage(t *testing.T) {
	body := []byte(`{"id":"x","usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18,"completion_tokens_details":{"reasoning_tokens":3}}}`)
	got := parseJSONUsage(body)
	if !got.Found || got.PromptTokens != 11 || got.CompletionTokens != 7 || got.TotalTokens != 18 {
		t.Fatalf("%+v", got)
	}
	if got.ReasoningTokens == nil || *got.ReasoningTokens != 3 {
		t.Fatalf("reasoning=%v", got.ReasoningTokens)
	}
}

func TestParseJSONUsageMissingIsIncomplete(t *testing.T) {
	got := parseJSONUsage([]byte(`{"id":"x","choices":[]}`))
	if got.Found {
		t.Fatalf("expected missing usage, got %+v", got)
	}
}

func TestParseJSONUsageSumsWhenTotalMissing(t *testing.T) {
	got := parseJSONUsage([]byte(`{"usage":{"prompt_tokens":4,"completion_tokens":6}}`))
	if !got.Found || got.TotalTokens != 10 {
		t.Fatalf("%+v", got)
	}
}

func TestParseSSEUsageTakesLastFrame(t *testing.T) {
	body := []byte(strings.Join([]string{
		`data: {"choices":[{"delta":{"content":"a"}}]}`,
		``,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":8,"completion_tokens":2,"total_tokens":10}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n"))
	got := parseSSEUsage(body)
	if !got.Found || got.TotalTokens != 10 || got.PromptTokens != 8 {
		t.Fatalf("%+v", got)
	}
}

func TestParseSSEUsageMissing(t *testing.T) {
	body := []byte("data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n")
	got := parseSSEUsage(body)
	if got.Found {
		t.Fatalf("%+v", got)
	}
}

func TestParseOpenAICachedTokensStayInsidePrompt(t *testing.T) {
	body := []byte(`{"usage":{"prompt_tokens":100,"completion_tokens":10,"total_tokens":110,"prompt_tokens_details":{"cached_tokens":40}}}`)
	got := parseJSONUsage(body)
	if !got.Found || got.PromptTokens != 100 || got.CompletionTokens != 10 || got.TotalTokens != 110 || got.CacheReadTokens != 40 {
		t.Fatalf("%+v", got)
	}
}

func TestParseAnthropicCacheAddedBackIntoPrompt(t *testing.T) {
	body := []byte(`{"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":50,"cache_creation_input_tokens":20}}`)
	got := parseJSONUsage(body)
	if !got.Found || got.PromptTokens != 80 || got.CompletionTokens != 5 || got.TotalTokens != 85 {
		t.Fatalf("%+v", got)
	}
	if got.CacheReadTokens != 50 || got.CacheWriteTokens != 20 {
		t.Fatalf("cache %+v", got)
	}
}

func TestParseTotalOnlyBecomesPrompt(t *testing.T) {
	got := parseJSONUsage([]byte(`{"usage":{"total_tokens":6}}`))
	if !got.Found || got.PromptTokens != 6 || got.CompletionTokens != 0 || got.TotalTokens != 6 {
		t.Fatalf("%+v", got)
	}
}

func TestParseEmptyUsageObjectIsMissing(t *testing.T) {
	got := parseJSONUsage([]byte(`{"usage":{"prompt_tokens":0,"completion_tokens":0,"total_tokens":0}}`))
	if got.Found {
		t.Fatalf("%+v", got)
	}
}

func TestLooksLikeStream(t *testing.T) {
	if !looksLikeStream("text/event-stream; charset=utf-8", nil) {
		t.Fatal("content-type")
	}
	if !looksLikeStream("application/json", []byte("data: {}\n")) {
		t.Fatal("body prefix")
	}
	if looksLikeStream("application/json", []byte(`{"id":"x"}`)) {
		t.Fatal("json should not look like stream")
	}
}
