package tokenhash

import (
	"strings"
	"testing"
)

func TestIssueNeverReturnsPlainInHash(t *testing.T) {
	plain, prefix, hash, err := Issue()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, PrefixTag) {
		t.Fatalf("plain=%s", plain)
	}
	if len(prefix) != PrefixLen {
		t.Fatalf("prefix len=%d", len(prefix))
	}
	if hash == plain || strings.Contains(hash, plain) {
		t.Fatal("hash must not contain plaintext")
	}
	if SumHex(plain) != hash {
		t.Fatal("hash mismatch")
	}
	if PrefixOf(plain) != prefix {
		t.Fatalf("prefix=%s got=%s", prefix, PrefixOf(plain))
	}
}

func TestLooksLikeKey(t *testing.T) {
	if LooksLikeKey("") || LooksLikeKey("sk-") || LooksLikeKey("Bearer sk-abc") {
		t.Fatal("expected false")
	}
	if !LooksLikeKey("sk-abc") {
		t.Fatal("expected true")
	}
}
