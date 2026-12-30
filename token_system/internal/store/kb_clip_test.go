package store

import (
	"strings"
	"testing"
)

func TestClipRunesKeepsShortAndCutsLong(t *testing.T) {
	if got := clipRunes("索引失败", 500); got != "索引失败" {
		t.Fatalf("%q", got)
	}
	got := clipRunes(strings.Repeat("错", 600), 500)
	if len([]rune(got)) != 500 {
		t.Fatalf("runes %d", len([]rune(got)))
	}
	if clipRunes("abc", 0) != "" {
		t.Fatal("non-positive limit")
	}
}
