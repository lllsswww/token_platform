package usage

import (
	"bytes"
	"encoding/json"
	"strings"
)

type extracted struct {
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  *int64
	Found            bool
}

type openaiUsage struct {
	PromptTokens             int64 `json:"prompt_tokens"`
	CompletionTokens         int64 `json:"completion_tokens"`
	TotalTokens              int64 `json:"total_tokens"`
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	PromptTokensDetails      *struct {
		CachedTokens     int64 `json:"cached_tokens"`
		CacheReadTokens  int64 `json:"cache_read_tokens"`
		CacheWriteTokens int64 `json:"cache_write_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type openaiEnvelope struct {
	Usage         *openaiUsage `json:"usage"`
	StepCount     int64        `json:"step_count"`
	ToolCallCount int64        `json:"tool_call_count"`
	AIMeta        *struct {
		StepCount     int64 `json:"step_count"`
		ToolCallCount int64 `json:"tool_call_count"`
	} `json:"ai_meta"`
}

type aiMeta struct {
	StepCount     int64
	ToolCallCount int64
}

func parseAIMeta(body []byte, stream bool) aiMeta {
	if stream {
		var last aiMeta
		for _, line := range bytes.Split(body, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
				continue
			}
			m := metaFromJSON(payload)
			if m.StepCount > 0 || m.ToolCallCount > 0 {
				last = m
			}
		}
		return last
	}
	return metaFromJSON(body)
}

func metaFromJSON(body []byte) aiMeta {
	var env openaiEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return aiMeta{}
	}
	out := aiMeta{StepCount: env.StepCount, ToolCallCount: env.ToolCallCount}
	if env.AIMeta != nil {
		if env.AIMeta.StepCount > 0 {
			out.StepCount = env.AIMeta.StepCount
		}
		if env.AIMeta.ToolCallCount > 0 {
			out.ToolCallCount = env.AIMeta.ToolCallCount
		}
	}
	return out
}

// ParsedUsage is the usage block the gateway stores with a cached response.
type ParsedUsage struct {
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	Found            bool
}

// Parse extracts usage from a JSON body or a completed SSE stream.
func Parse(body []byte, stream bool) ParsedUsage {
	got := parseUsage(body, stream)
	out := ParsedUsage{
		PromptTokens:     got.PromptTokens,
		CompletionTokens: got.CompletionTokens,
		TotalTokens:      got.TotalTokens,
		CacheReadTokens:  got.CacheReadTokens,
		CacheWriteTokens: got.CacheWriteTokens,
		Found:            got.Found,
	}
	if got.ReasoningTokens != nil {
		out.ReasoningTokens = *got.ReasoningTokens
	}
	return out
}

func parseUsage(body []byte, stream bool) extracted {
	if len(bytes.TrimSpace(body)) == 0 {
		return extracted{}
	}
	if stream {
		return parseSSEUsage(body)
	}
	return parseJSONUsage(body)
}

func parseJSONUsage(body []byte) extracted {
	var env openaiEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return extracted{}
	}
	return fromOpenAI(env.Usage)
}

func parseSSEUsage(body []byte) extracted {
	var last extracted
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
			continue
		}
		var env openaiEnvelope
		if err := json.Unmarshal(payload, &env); err != nil {
			continue
		}
		got := fromOpenAI(env.Usage)
		if got.Found {
			last = got
		}
	}
	return last
}

func fromOpenAI(u *openaiUsage) extracted {
	if u == nil {
		return extracted{}
	}
	prompt := u.PromptTokens
	completion := u.CompletionTokens
	// Anthropic reports input_tokens excluding cache. OpenAI prompt_tokens already includes cached_tokens.
	anthropicPrompt := false
	if prompt == 0 && u.InputTokens > 0 {
		prompt = u.InputTokens
		anthropicPrompt = true
	}
	if completion == 0 && u.OutputTokens > 0 {
		completion = u.OutputTokens
	}
	cacheRead, cacheWrite := cacheCounts(u)
	if anthropicPrompt {
		prompt += cacheRead + cacheWrite
	}
	if prompt+completion == 0 && u.TotalTokens > 0 {
		prompt = u.TotalTokens
	}
	if prompt < 0 {
		prompt = 0
	}
	if completion < 0 {
		completion = 0
	}
	if prompt == 0 && completion == 0 {
		return extracted{}
	}
	if cacheRead+cacheWrite > prompt {
		cacheRead, cacheWrite = 0, 0
	}
	out := extracted{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      prompt + completion,
		CacheReadTokens:  cacheRead,
		CacheWriteTokens: cacheWrite,
		Found:            true,
	}
	if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > 0 {
		v := u.CompletionTokensDetails.ReasoningTokens
		if v <= completion {
			out.ReasoningTokens = &v
		}
	}
	return out
}

func cacheCounts(u *openaiUsage) (read, write int64) {
	if u.PromptTokensDetails != nil {
		read = u.PromptTokensDetails.CacheReadTokens
		if read == 0 {
			read = u.PromptTokensDetails.CachedTokens
		}
		write = u.PromptTokensDetails.CacheWriteTokens
	}
	if u.CacheReadInputTokens > 0 {
		read = u.CacheReadInputTokens
	}
	if u.CacheCreationInputTokens > 0 {
		write = u.CacheCreationInputTokens
	}
	if read < 0 {
		read = 0
	}
	if write < 0 {
		write = 0
	}
	return read, write
}

func looksLikeStream(contentType string, body []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/event-stream") {
		return true
	}
	trim := bytes.TrimSpace(body)
	return bytes.HasPrefix(trim, []byte("data:"))
}
