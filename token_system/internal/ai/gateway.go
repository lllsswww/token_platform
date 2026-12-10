package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type ChatRequest struct {
	Model     string           `json:"model"`
	Messages  []Message        `json:"messages"`
	Tools     []map[string]any `json:"tools,omitempty"`
	Stream    bool             `json:"stream"`
	MaxTokens int              `json:"max_tokens,omitempty"`
}

type ChatUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type ChatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Index        int     `json:"index"`
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage     ChatUsage `json:"usage"`
	ChannelID string    `json:"-"`
	RequestID string    `json:"-"`
}

type Gateway struct {
	Base        string
	InternalKey string
	HTTP        *http.Client
}

func NewGateway(base, key string) *Gateway {
	return &Gateway{
		Base:        strings.TrimRight(strings.TrimSpace(base), "/"),
		InternalKey: strings.TrimSpace(key),
		HTTP:        &http.Client{Timeout: 120 * time.Second},
	}
}

func (g *Gateway) Chat(ctx context.Context, parentRequestID string, req ChatRequest) (ChatResponse, error) {
	if g == nil || g.Base == "" {
		return ChatResponse{}, fmt.Errorf("gateway client not configured")
	}
	req.Stream = false
	raw, err := json.Marshal(req)
	if err != nil {
		return ChatResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.Base+"/v1/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return ChatResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Internal-Key", g.InternalKey)
	httpReq.Header.Set("X-Parent-Request-Id", parentRequestID)
	res, err := g.HTTP.Do(httpReq)
	if err != nil {
		return ChatResponse{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	partial := ChatResponse{
		ChannelID: strings.TrimSpace(res.Header.Get("X-Target-Channel")),
		RequestID: strings.TrimSpace(res.Header.Get("X-Request-Id")),
	}
	if res.StatusCode >= 300 {
		return partial, fmt.Errorf("inner chat %s: %s", res.Status, strings.TrimSpace(string(body)))
	}
	var out ChatResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return partial, err
	}
	if out.Usage.TotalTokens == 0 {
		out.Usage.TotalTokens = out.Usage.PromptTokens + out.Usage.CompletionTokens
	}
	out.ChannelID = strings.TrimSpace(res.Header.Get("X-Target-Channel"))
	out.RequestID = strings.TrimSpace(res.Header.Get("X-Request-Id"))
	return out, nil
}

func FirstContent(resp ChatResponse) string {
	if len(resp.Choices) == 0 {
		return ""
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content)
}

func FirstToolCalls(resp ChatResponse) []ToolCall {
	if len(resp.Choices) == 0 {
		return nil
	}
	return resp.Choices[0].Message.ToolCalls
}
