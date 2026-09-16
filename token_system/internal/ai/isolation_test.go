package ai

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageDoesNotImportBilling(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(".", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		for _, bad := range []string{
			"token_system/internal/billing",
			"token_system/internal/commerce",
			"token_system/internal/auth",
			"accounts",
			"price_plan",
			"ledger",
		} {
			if bad == "accounts" || bad == "price_plan" || bad == "ledger" {
				if strings.Contains(s, "token_system/internal/"+bad) || strings.Contains(s, `"`+bad+`"`) {
					t.Fatalf("%s mentions %s", e.Name(), bad)
				}
				continue
			}
			if strings.Contains(s, bad) {
				t.Fatalf("%s imports %s", e.Name(), bad)
			}
		}
	}
}

func TestChunkAndEmbed(t *testing.T) {
	parts := SplitText(strings.Repeat("知识库切片测试。", 80), 80, 20)
	if len(parts) < 2 {
		t.Fatalf("chunks=%d", len(parts))
	}
	vec := HashEmbedder{}.Embed([]string{"token 工厂", "token 工厂", "完全无关的句子"})
	if Cosine(vec[0], vec[1]) < 0.99 {
		t.Fatalf("same text must match, got %f", Cosine(vec[0], vec[1]))
	}
	if Cosine(vec[0], vec[2]) > Cosine(vec[0], vec[1]) {
		t.Fatal("unrelated text scored higher")
	}
}

func TestSchemaRequired(t *testing.T) {
	schema := []byte(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"],"additionalProperties":false}`)
	if err := ValidateJSONSchema(schema, map[string]any{}); err == nil {
		t.Fatal("expected missing query")
	}
	if err := ValidateJSONSchema(schema, map[string]any{"query": "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateJSONSchema(schema, map[string]any{"query": "hi", "nope": 1}); err == nil {
		t.Fatal("unexpected field")
	}
}
