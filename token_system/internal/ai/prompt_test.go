package ai

import (
	"encoding/json"
	"testing"

	"token_system/internal/store"
)

func TestRAGSystemPromptFallback(t *testing.T) {
	if got := ragSystemPrompt(store.KnowledgeBase{}); got != defaultRAGSystemPrompt {
		t.Fatalf("empty prompt: %q", got)
	}
	if got := ragSystemPrompt(store.KnowledgeBase{SystemPrompt: "  只用手册回答  "}); got != "只用手册回答" {
		t.Fatalf("custom prompt: %q", got)
	}
}

func TestResolveChatModel(t *testing.T) {
	s := &Service{ChatModel: "demo-gpu"}
	if got := s.resolveChatModel(""); got != "demo-gpu" {
		t.Fatalf("fallback: %q", got)
	}
	if got := s.resolveChatModel("  other-model  "); got != "other-model" {
		t.Fatalf("override: %q", got)
	}
}

func TestAgentSystemPromptFromWorkflow(t *testing.T) {
	if got := agentSystemPrompt(store.AgentDef{}); got != defaultAgentSystemPrompt {
		t.Fatalf("empty prompt: %q", got)
	}
	raw, _ := json.Marshal(map[string]string{"system_prompt": "先检索再回答"})
	got := agentSystemPrompt(store.AgentDef{WorkflowJSON: raw})
	if got != "先检索再回答" {
		t.Fatalf("workflow prompt: %q", got)
	}
}
