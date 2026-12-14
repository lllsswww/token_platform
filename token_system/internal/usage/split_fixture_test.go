package usage

import (
	"encoding/json"
	"strings"
	"testing"
)

// 测试替身：固定用量解析口径。prompt_tokens 含缓存；超限缓存在解析层记 0；超限推理不单列。
func TestFixtureUsageBuckets(t *testing.T) {
	t.Run("openai cached_tokens stay inside prompt", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"prompt_tokens":100,"completion_tokens":8,"total_tokens":108,"prompt_tokens_details":{"cached_tokens":30},"completion_tokens_details":{"reasoning_tokens":2}}}`), false)
		if !got.Found || got.PromptTokens != 100 || got.CacheReadTokens != 30 || got.ReasoningTokens != 2 || got.TotalTokens != 108 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("anthropic adds cache when prompt_tokens is 0", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"prompt_tokens":0,"input_tokens":10,"cache_read_input_tokens":4,"cache_creation_input_tokens":2,"output_tokens":3}}`), false)
		if got.PromptTokens != 16 || got.CacheReadTokens != 4 || got.CacheWriteTokens != 2 || got.CompletionTokens != 3 || got.TotalTokens != 19 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("prompt_tokens already set is not increased by cache", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"prompt_tokens":20,"input_tokens":10,"cache_read_input_tokens":4,"cache_creation_input_tokens":2,"output_tokens":1}}`), false)
		if got.PromptTokens != 20 || got.CacheReadTokens != 4 || got.CacheWriteTokens != 2 || got.TotalTokens != 21 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("only total_tokens lands in prompt_tokens", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"total_tokens":15}}`), false)
		if got.PromptTokens != 15 || got.CompletionTokens != 0 || got.TotalTokens != 15 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("cache over prompt is cleared", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":12}}}`), false)
		if got.CacheReadTokens != 0 || got.CacheWriteTokens != 0 || got.PromptTokens != 10 {
			t.Fatalf("%+v", got)
		}
	})
	t.Run("reasoning over completion is not listed", func(t *testing.T) {
		got := Parse([]byte(`{"usage":{"prompt_tokens":10,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":9}}}`), false)
		if got.ReasoningTokens != 0 || got.CompletionTokens != 5 || got.TotalTokens != 15 {
			t.Fatalf("%+v", got)
		}
	})
	raw, err := json.Marshal(Event{RequestID: "req-1", PromptTokens: 3})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "cost_amount") {
		t.Fatalf("event must not carry cost_amount: %s", raw)
	}
}
