package observe

import "testing"

func TestNormalizeStepsKeepsWhitelist(t *testing.T) {
	got := normalizeSteps("parent-1", []Step{
		{Index: 1, Type: "model", Summary: longText(300), Model: "demo gpu", TenantID: 7, StudioConversationID: "conv-1"},
		{Index: 2, Type: StepRetrieve, HitCount: 25, CitationIDs: manyIDs(25), Summary: "片段正文不该留下"},
		{Index: 3, Type: StepGuardrail, Status: "alert", Checker: "keyword", RuleID: "12", Summary: "命中词", ReviewError: "boom"},
		{Index: 4, Type: "not-a-step"},
	})
	if len(got) != 3 {
		t.Fatalf("steps=%d", len(got))
	}
	if got[0].Type != StepGeneration || got[0].StudioConversationID != "conv-1" || got[0].TenantID != 7 {
		t.Fatalf("generation %+v", got[0])
	}
	if len([]rune(got[0].Summary)) > maxStepSummary+1 {
		t.Fatalf("summary too long %q", got[0].Summary)
	}
	if got[0].Model != "demogpu" {
		t.Fatalf("model %q", got[0].Model)
	}
	if got[1].Summary != "" || got[1].HitCount != 25 || len(got[1].CitationIDs) != maxCitationIDs {
		t.Fatalf("retrieve %+v", got[1])
	}
	if got[2].Summary != "" || got[2].ReviewError != "" || got[2].Status != "alert" || got[2].Checker != "keyword" {
		t.Fatalf("guardrail %+v", got[2])
	}
}

func TestStepsWithoutTenantDropStudio(t *testing.T) {
	got := normalizeSteps("p", []Step{{Index: 1, Type: StepGeneration, TenantID: 0, StudioConversationID: "conv-9"}})
	if got[0].StudioConversationID != "" {
		t.Fatal(got[0].StudioConversationID)
	}
}

func TestRecordStepsNilRedis(t *testing.T) {
	var seen []Step
	tr := &Tracer{}
	tr.SetStepSink(func(_ string, steps []Step) { seen = steps })
	tr.RecordSteps(nil, "parent-123", []Step{{Index: 1, Type: StepTool, Tool: "echo", Summary: "ok"}})
	if len(seen) != 1 || seen[0].Type != StepTool || seen[0].ParentRequestID != "parent-123" {
		t.Fatalf("%+v", seen)
	}
}

func longText(n int) string {
	b := make([]rune, n)
	for i := range b {
		b[i] = '文'
	}
	return string(b)
}

func manyIDs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "c" + string(rune('a'+i%26))
	}
	return out
}
