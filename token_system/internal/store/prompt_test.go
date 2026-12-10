package store

import (
	"encoding/json"
	"testing"
)

func TestDecidePromptSave(t *testing.T) {
	column, action := DecidePromptSave("原文", "原文", "原文")
	if column != "原文" || action != PromptKeep {
		t.Fatalf("unchanged %q %s", column, action)
	}
	column, action = DecidePromptSave("原文", "发布版", "发布版")
	if column != "原文" || action != PromptKeep {
		t.Fatalf("same production %q %s", column, action)
	}
	column, action = DecidePromptSave("原文", "原文", "新版本")
	if column != "原文" || action != PromptPublish {
		t.Fatalf("publish %q %s", column, action)
	}
	column, action = DecidePromptSave("原文", "发布版", "  ")
	if column != "" || action != PromptClear {
		t.Fatalf("clear %q %s", column, action)
	}
	column, action = DecidePromptSave("", "", "第一版")
	if column != "" || action != PromptPublish {
		t.Fatalf("first %q %s", column, action)
	}
}

func TestWorkflowWithStoredPromptLeavesOtherFields(t *testing.T) {
	raw := json.RawMessage(`{"type":"react","system_prompt":"线上文本","tools":["echo"]}`)
	got := WorkflowWithStoredPrompt(raw, "库内原文")
	var obj map[string]any
	if err := json.Unmarshal(got, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["system_prompt"] != "库内原文" || obj["type"] != "react" {
		t.Fatalf("%s", got)
	}
	cleared := WorkflowWithStoredPrompt(raw, "")
	var again map[string]any
	if err := json.Unmarshal(cleared, &again); err != nil {
		t.Fatal(err)
	}
	if _, ok := again["system_prompt"]; ok || again["type"] != "react" {
		t.Fatalf("cleared %s", cleared)
	}
}
