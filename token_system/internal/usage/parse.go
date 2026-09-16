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
	ReasoningTokens  *int64
	Found            bool
}

type openaiUsage struct {
	PromptTokens            int64 `json:"prompt_tokens"`
	CompletionTokens        int64 `json:"completion_tokens"`
	TotalTokens             int64 `json:"total_tokens"`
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
	out := extracted{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
		Found:            true,
	}
	if out.TotalTokens == 0 && (out.PromptTokens > 0 || out.CompletionTokens > 0) {
		out.TotalTokens = out.PromptTokens + out.CompletionTokens
	}
	if u.CompletionTokensDetails != nil && u.CompletionTokensDetails.ReasoningTokens > 0 {
		v := u.CompletionTokensDetails.ReasoningTokens
		out.ReasoningTokens = &v
	}
	return out
}

func looksLikeStream(contentType string, body []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/event-stream") {
		return true
	}
	trim := bytes.TrimSpace(body)
	return bytes.HasPrefix(trim, []byte("data:"))
}
