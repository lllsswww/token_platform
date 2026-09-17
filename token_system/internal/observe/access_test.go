package observe

import "testing"

func TestRedactTokenPrefixKeepsShortPrefix(t *testing.T) {
	if got := RedactTokenPrefix("ab12cd34ef56"); got != "ab12cd34ef56" {
		t.Fatalf("got %s", got)
	}
}

func TestLooksLikeSecret(t *testing.T) {
	if !LooksLikeSecret("sk-aaaaaaaaaaaaaaaaaaaa") {
		t.Fatal("full key must look like a secret")
	}
	if LooksLikeSecret("ab12cd34ef56") {
		t.Fatal("token prefix must not look like a secret")
	}
}
