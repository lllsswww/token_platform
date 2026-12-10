package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/observe"
	"token_system/internal/store"
)

type AgentResult struct {
	Content       string      `json:"content"`
	Usage         ChatUsage   `json:"usage"`
	Steps         int         `json:"step_count"`
	ToolCallCount int         `json:"tool_call_count"`
	Trace         []AgentStep `json:"trace"`
}

type AgentStep struct {
	Index   int    `json:"index"`
	Kind    string `json:"kind"`
	Tool    string `json:"tool,omitempty"`
	Content string `json:"content,omitempty"`
	Tokens  int64  `json:"tokens,omitempty"`
}

type Workflow struct {
	Type string `json:"type"`
}

func (s *Service) RunAgent(ctx context.Context, parentID string, tenantID int64, def store.AgentDef, question, studioID string) (AgentResult, error) {
	if err := s.ready(); err != nil {
		return AgentResult{}, err
	}
	max := def.MaxSteps
	if max <= 0 {
		max = s.DefaultMaxSteps
	}
	if max > 50 {
		max = 50
	}
	tools := make([]store.Tool, 0)
	for _, name := range def.ToolNames {
		t, ok, err := s.Store.ToolEnabledForTenant(tenantID, name)
		if err != nil {
			return AgentResult{}, err
		}
		if ok {
			tools = append(tools, t)
		}
	}
	sys := agentSystemPrompt(def)
	messages := []Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: question},
	}
	specs := OpenAITools(tools)
	var usage ChatUsage
	var trace []AgentStep
	var steps []observe.Step
	flush := func() { s.recordSteps(ctx, parentID, steps) }
	toolCalls := 0
	for step := 1; step <= max; step++ {
		genStarted := time.Now()
		resp, err := s.Gateway.Chat(ctx, parentID, ChatRequest{
			Model:    s.ChatModel,
			Messages: messages,
			Tools:    specs,
		})
		if err != nil {
			steps = append(steps, s.generationStep(parentID, tenantID, studioID, step, genStarted, "error", s.ChatModel, def.PromptVersionID, resp, ""))
			flush()
			return AgentResult{}, err
		}
		usage.PromptTokens += resp.Usage.PromptTokens
		usage.CompletionTokens += resp.Usage.CompletionTokens
		usage.TotalTokens += resp.Usage.TotalTokens
		calls := FirstToolCalls(resp)
		if len(calls) == 0 {
			calls = parseReact(FirstContent(resp), tools)
		}
		if len(calls) == 0 {
			content := FirstContent(resp)
			summary := clip(content, 240)
			trace = append(trace, AgentStep{Index: step, Kind: "model", Content: summary, Tokens: resp.Usage.TotalTokens})
			steps = append(steps, s.generationStep(parentID, tenantID, studioID, step, genStarted, "ok", s.ChatModel, def.PromptVersionID, resp, summary))
			flush()
			return AgentResult{Content: content, Usage: usage, Steps: step, ToolCallCount: toolCalls, Trace: trace}, nil
		}
		msg := resp.Choices[0].Message
		if msg.Role == "" {
			msg.Role = "assistant"
		}
		if len(msg.ToolCalls) == 0 {
			msg.ToolCalls = calls
		}
		messages = append(messages, msg)
		summary := clip(FirstContent(resp), 160)
		trace = append(trace, AgentStep{Index: step, Kind: "model", Content: summary, Tokens: resp.Usage.TotalTokens})
		steps = append(steps, s.generationStep(parentID, tenantID, studioID, step, genStarted, "ok", s.ChatModel, def.PromptVersionID, resp, summary))
		flush()
		for _, call := range calls {
			args, err := ParseArgs(json.RawMessage(call.Function.Arguments))
			if err != nil {
				return AgentResult{}, err
			}
			toolStarted := time.Now()
			res, err := s.Tools.Execute(ctx, tenantID, call.Function.Name, args)
			status := "ok"
			if err != nil {
				res = ToolResult{Name: call.Function.Name, Content: err.Error()}
				status = "error"
			}
			toolCalls++
			id := call.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", toolCalls)
			}
			messages = append(messages, Message{Role: "tool", Name: res.Name, ToolCallID: id, Content: res.Content})
			toolSummary := clip(res.Content, 240)
			trace = append(trace, AgentStep{Index: step, Kind: "tool", Tool: res.Name, Content: toolSummary})
			toolStep := s.stepBase(parentID, tenantID, studioID, step, observe.StepTool)
			toolStep.DurationMS = time.Since(toolStarted).Milliseconds()
			toolStep.Status = status
			toolStep.Tool = res.Name
			toolStep.Summary = toolSummary
			steps = append(steps, toolStep)
			flush()
		}
	}
	return AgentResult{}, platformError{status: 429, code: httperr.CodeAgentStepLimited, msg: fmt.Sprintf("exceeded max_steps=%d", max)}
}

func parseReact(text string, tools []store.Tool) []ToolCall {
	text = strings.TrimSpace(text)
	if text == "" || len(tools) == 0 {
		return nil
	}
	lower := strings.ToLower(text)
	if !strings.Contains(lower, "action:") {
		return nil
	}
	name := ""
	for _, t := range tools {
		if strings.Contains(lower, strings.ToLower(t.Name)) {
			name = t.Name
			break
		}
	}
	if name == "" {
		return nil
	}
	args := "{}"
	if i := strings.Index(lower, "action input:"); i >= 0 {
		rest := strings.TrimSpace(text[i+len("action input:"):])
		if strings.HasPrefix(rest, "{") {
			args = rest
		} else {
			raw, _ := json.Marshal(map[string]any{"text": rest, "query": rest})
			args = string(raw)
		}
	}
	var call ToolCall
	call.ID = "react-1"
	call.Type = "function"
	call.Function.Name = name
	call.Function.Arguments = args
	return []ToolCall{call}
}

func clip(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}

const defaultAgentSystemPrompt = "你是有限步数的助手。需要事实时调用工具。工具都是只读的。不要捏造工具结果。"

func agentSystemPrompt(def store.AgentDef) string {
	if s := strings.TrimSpace(def.SystemPrompt); s != "" {
		return s
	}
	if s := workflowSystemPrompt(def.WorkflowJSON); s != "" {
		return s
	}
	return defaultAgentSystemPrompt
}

func workflowSystemPrompt(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		SystemPrompt string `json:"system_prompt"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	return strings.TrimSpace(obj.SystemPrompt)
}
