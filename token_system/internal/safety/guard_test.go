package safety

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/snapshot"
)

func TestMatcherFindsChineseAndASCII(t *testing.T) {
	m := NewMatcher([]string{"炸弹", "secret"})
	hits := m.Find("这里有炸弹和secret")
	if len(hits) < 2 {
		t.Fatalf("hits=%v", hits)
	}
	out := ReplaceSpans("这里有炸弹和secret", hits, "***")
	if strings.Contains(out, "炸弹") || strings.Contains(out, "secret") {
		t.Fatalf("replace failed: %s", out)
	}
}

func TestCheckInputBlockDoesNotRewrite(t *testing.T) {
	g := New(nil, nil)
	snap := snapshot.Snapshot{
		Version:     "v1",
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "违禁"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 9, Scope: "global", Kind: KindKeyword, Action: ActionBlock,
			Extra: json.RawMessage(`{"wordlist_id":1}`),
		}},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"含违禁词"}]}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		RequestID: "r1", TenantID: 2, Model: "demo", Path: "/v1/chat/completions", Body: body,
	})
	if res.Code != httperr.CodeContentBlocked {
		t.Fatalf("code=%s", res.Code)
	}
}

func TestCheckInputReplaceRewritesBody(t *testing.T) {
	g := New(nil, nil)
	snap := snapshot.Snapshot{
		Version:     "v1",
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "13800138000"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 3, Scope: "global", Kind: KindKeyword, Action: ActionReplace,
			Extra: json.RawMessage(`{"wordlist_id":1,"replace":"[PHONE]"}`),
		}},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"call 13800138000 please"}]}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		RequestID: "r2", TenantID: 2, Model: "demo", Path: "/v1/chat/completions", Body: body,
	})
	if !res.OK() {
		t.Fatalf("unexpected block %s", res.Code)
	}
	if !strings.Contains(string(res.Body), "[PHONE]") || strings.Contains(string(res.Body), "13800138000") {
		t.Fatalf("body=%s", res.Body)
	}
}

func TestCheckInputRegexAlertPasses(t *testing.T) {
	hits := &MemoryHits{}
	g := New(hits, nil)
	snap := snapshot.Snapshot{
		Version: "v1",
		SafetyRules: []snapshot.SafetyRule{{
			ID: 4, Scope: "global", Kind: KindRegex, Action: ActionAlert,
			Extra: json.RawMessage(`{"pattern":"1\\d{10}"}`),
		}},
	}
	body := []byte(`{"model":"demo","prompt":"my phone is 13912345678"}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		RequestID: "r3", TenantID: 2, Model: "demo", Path: "/v1/completions", Body: body,
	})
	if !res.OK() {
		t.Fatalf("alert must pass, code=%s", res.Code)
	}
	got, _ := hits.Recent(0, 10)
	if len(got) == 0 || got[0].RequestID != "r3" {
		t.Fatalf("expected hit log, got %+v", got)
	}
}

func TestHotUpdatePicksNewWords(t *testing.T) {
	g := New(nil, nil)
	snap := snapshot.Snapshot{Version: "1", SafetyRules: []snapshot.SafetyRule{{
		ID: 1, Scope: "global", Kind: KindKeyword, Action: ActionBlock,
		Extra: json.RawMessage(`{"wordlist_id":1}`),
	}}}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"hello 新词"}]}`)
	in := Input{RequestID: "h", TenantID: 1, Model: "demo", Path: "/v1/chat/completions", Body: body}
	if res := g.CheckInput(context.Background(), &snap, in); !res.OK() {
		t.Fatal("empty wordlist must pass")
	}
	snap.Version = "2"
	snap.SafetyWords = []snapshot.SafetyWord{{ListID: 1, Word: "新词"}}
	if res := g.CheckInput(context.Background(), &snap, in); res.Code != httperr.CodeContentBlocked {
		t.Fatalf("updated wordlist must block, code=%s", res.Code)
	}
}

func TestTenantCanDisableInput(t *testing.T) {
	g := New(nil, nil)
	extra, _ := json.Marshal(map[string]any{"wordlist_id": 1, "input_enabled": false})
	snap := snapshot.Snapshot{
		Version:     "t",
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "bad"}},
		SafetyRules: []snapshot.SafetyRule{
			{ID: 1, Scope: "global", Kind: KindKeyword, Action: ActionBlock, Extra: json.RawMessage(`{"wordlist_id":1}`)},
			{ID: 2, Scope: "tenant", ScopeID: 9, Kind: KindKeyword, Action: ActionAlert, Extra: extra},
		},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"bad"}]}`)
	if res := g.CheckInput(context.Background(), &snap, Input{TenantID: 9, Model: "demo", Path: "/v1/chat/completions", Body: body}); !res.OK() {
		t.Fatalf("tenant disable must pass, %s", res.Code)
	}
	if res := g.CheckInput(context.Background(), &snap, Input{TenantID: 8, Model: "demo", Path: "/v1/chat/completions", Body: body}); res.Code != httperr.CodeContentBlocked {
		t.Fatalf("other tenant must still block, %s", res.Code)
	}
}

func TestCheckOutputBlock(t *testing.T) {
	g := New(nil, nil)
	snap := snapshot.Snapshot{
		Version:     "o",
		SafetyWords: []snapshot.SafetyWord{{ListID: 1, Word: "leak"}},
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: KindKeyword, Action: ActionBlock, CheckOutput: true,
			Extra: json.RawMessage(`{"wordlist_id":1}`),
		}},
	}
	body := []byte(`{"choices":[{"message":{"role":"assistant","content":"do not leak this"}}]}`)
	res := g.CheckOutput(context.Background(), &snap, Output{
		RequestID: "o1", TenantID: 1, Model: "demo", Path: "/v1/chat/completions",
		ContentType: "application/json", Body: body,
	})
	if res.Code != httperr.CodeOutputBlocked {
		t.Fatalf("code=%s", res.Code)
	}
}

func TestReviewFailClosed(t *testing.T) {
	g := New(nil, failReviewer{})
	snap := snapshot.Snapshot{
		Version: "r",
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: KindModelReview, Action: ActionBlock,
			Extra: json.RawMessage(`{"review_channel_id":7,"timeout_policy":"fail_closed"}`),
		}},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"hello"}]}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		RequestID: "x", TenantID: 1, Model: "demo", Path: "/v1/chat/completions", Body: body,
	})
	if res.Code != httperr.CodeContentRisky {
		t.Fatalf("fail_closed must be CONTENT_RISKY, got %s", res.Code)
	}
}

func TestReviewFailOpen(t *testing.T) {
	g := New(nil, failReviewer{})
	snap := snapshot.Snapshot{
		Version: "r",
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: KindModelReview, Action: ActionBlock,
			Extra: json.RawMessage(`{"review_channel_id":7,"timeout_policy":"fail_open"}`),
		}},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"hello"}]}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		TenantID: 1, Model: "demo", Path: "/v1/chat/completions", Body: body,
	})
	if !res.OK() {
		t.Fatalf("fail_open must pass, %s", res.Code)
	}
}

func TestReviewRiskyRejects(t *testing.T) {
	g := New(nil, riskyReviewer{})
	snap := snapshot.Snapshot{
		Version: "r",
		SafetyRules: []snapshot.SafetyRule{{
			ID: 1, Scope: "global", Kind: KindModelReview, Action: ActionBlock,
			Extra: json.RawMessage(`{"review_channel_id":7,"on_risk":"reject"}`),
		}},
	}
	body := []byte(`{"model":"demo","messages":[{"role":"user","content":"hello"}]}`)
	res := g.CheckInput(context.Background(), &snap, Input{
		TenantID: 1, Model: "demo", Path: "/v1/chat/completions", Body: body,
	})
	if res.Code != httperr.CodeContentRisky {
		t.Fatalf("got %s", res.Code)
	}
}

type failReviewer struct{}

func (failReviewer) Review(context.Context, *snapshot.Snapshot, int64, string, string, time.Duration) (bool, error) {
	return false, errReviewUnavailable
}

type riskyReviewer struct{}

func (riskyReviewer) Review(context.Context, *snapshot.Snapshot, int64, string, string, time.Duration) (bool, error) {
	return true, nil
}
