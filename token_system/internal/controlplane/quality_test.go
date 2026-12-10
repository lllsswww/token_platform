package controlplane

import (
	"strings"
	"testing"

	"token_system/internal/observe"
)

func TestParseScoreDraftRejectsMessagesAndNonFinite(t *testing.T) {
	if _, err := parseScoreDraft([]byte(`{"name":"relevance","source":"manual","value":1,"messages":[{"role":"user","content":"secret"}]}`)); err == nil || !strings.Contains(err.Error(), "messages") {
		t.Fatal(err)
	}
	if _, err := parseScoreDraft([]byte(`{"name":"relevance","source":"manual","value":"NaN"}`)); err == nil {
		t.Fatal("expected non-finite rejection")
	}
	got, err := parseScoreDraft([]byte(`{"name":"relevance","source":"manual","value":"4","note":"抽检"}`))
	if err != nil || got.Value != "4.00000000" || got.Source != "manual" {
		t.Fatalf("%+v %v", got, err)
	}
	note := strings.Repeat("字", 241)
	if _, err := parseScoreDraft([]byte(`{"name":"relevance","source":"manual","value":1,"note":"` + note + `"}`)); err == nil {
		t.Fatal("expected note limit")
	}
	rule, err := parseScoreDraft([]byte(`{"name":"citation_ok","source":"rule"}`))
	if err != nil || !rule.Rule || rule.Value != "" || rule.Writer != "citation_ok" {
		t.Fatalf("%+v %v", rule, err)
	}
}

func TestCitationExistsReadsIDsOnly(t *testing.T) {
	if citationExists(nil) {
		t.Fatal("empty")
	}
	if citationExists([]observe.Step{{Type: observe.StepRetrieve, HitCount: 3}}) {
		t.Fatal("count without ids is not a citation")
	}
	if !citationExists([]observe.Step{{Type: observe.StepRetrieve, CitationIDs: []string{"c1"}}}) {
		t.Fatal("expected citation")
	}
}
