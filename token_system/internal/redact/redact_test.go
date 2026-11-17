package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicTextCutsTheDetail(t *testing.T) {
	msg := "没有任何集群能提供存储。" + DetailMark + "集群 A 缺 存储（sto-100）"
	got := PublicText(msg)
	if got != "没有任何集群能提供存储。" {
		t.Fatalf("got %q", got)
	}
	if PublicText("没有标记的文字") != "没有标记的文字" {
		t.Fatal("a text without detail must not change")
	}
	// a rollback_reason cut by the column length can end inside the mark: no remnant of it is shown
	if got := PublicText("原因。" + string([]rune(DetailMark)[:3])); got != "原因。" {
		t.Fatalf("got %q", got)
	}
}

func TestTruncateKeepsThePublicPartFirst(t *testing.T) {
	msg := "公开文字" + DetailMark + strings.Repeat("集", 600)
	cut := Truncate(msg, 100)
	if len([]rune(cut)) != 100 || !strings.HasPrefix(cut, "公开文字") {
		t.Fatalf("cut %q", cut)
	}
	if PublicText(cut) != "公开文字" {
		t.Fatalf("public part of the cut text: %q", PublicText(cut))
	}
	if Truncate("短", 100) != "短" {
		t.Fatal("a short text must not change")
	}
}

func TestScrubJSONRemovesInfraKeysAtAnyDepth(t *testing.T) {
	raw := json.RawMessage(`{"pool_id":3,"cluster_ref":"A","node_name":"n1","gpu_count":4,"price":1.10,"big":12345678901234567890,` +
		`"items":[{"sku_code":"x","spec":{"cluster_ref":"B","capacity_gb":100}}]}`)
	out := string(ScrubJSON(raw))
	for _, leaked := range []string{"cluster_ref", "node_name", `"A"`, `"B"`, `"n1"`} {
		if strings.Contains(out, leaked) {
			t.Fatalf("%s survived: %s", leaked, out)
		}
	}
	for _, kept := range []string{`"pool_id":3`, `"gpu_count":4`, `"price":1.10`, "12345678901234567890", `"capacity_gb":100`, `"sku_code":"x"`} {
		if !strings.Contains(out, kept) {
			t.Fatalf("%s was lost: %s", kept, out)
		}
	}
}

func TestScrubJSONLeavesWhatItCannotParse(t *testing.T) {
	if got := ScrubJSON(nil); got != nil {
		t.Fatalf("nil -> %q", got)
	}
	bad := json.RawMessage(`{not json`)
	if string(ScrubJSON(bad)) != string(bad) {
		t.Fatal("invalid json must come back unchanged")
	}
}
