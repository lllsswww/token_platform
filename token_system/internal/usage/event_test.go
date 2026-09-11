package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestEventJSONUsesPhase06FieldNames(t *testing.T) {
	ev := Event{
		SchemaVersion:    1,
		RequestID:        "req-json",
		TenantID:         2,
		TokenID:          3,
		Model:            "demo-model",
		ChannelID:        4,
		PromptTokens:     5,
		CompletionTokens: 9,
		TotalTokens:      14,
		StatusCode:       200,
		LatencyMs:        11,
		CreatedAt:        time.Date(2026, 9, 10, 8, 0, 0, 0, time.UTC),
	}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, key := range []string{`"request_id"`, `"tenant_id"`, `"token_id"`, `"prompt_tokens"`, `"schema_version"`} {
		if !strings.Contains(s, key) {
			t.Fatalf("missing %s in %s", key, s)
		}
	}
	if strings.Contains(s, "cost") {
		t.Fatalf("cost leaked: %s", s)
	}
}
