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
	Usage *openaiUsage `json:"usage"`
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
