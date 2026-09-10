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
