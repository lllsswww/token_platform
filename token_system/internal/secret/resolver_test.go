package secret

import "testing"

func TestLocalAESRoundTrip(t *testing.T) {
	r, err := NewLocalAES("test-master")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := r.Seal("sk-hello")
	if err != nil {
		t.Fatal(err)
	}
	if ref == "sk-hello" {
		t.Fatal("credential stored in plaintext")
	}
	got, err := r.Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	if got != "sk-hello" {
		t.Fatalf("got %q", got)
	}
}

func TestLocalAESRejectsPlainRef(t *testing.T) {
	r, err := NewLocalAES("test-master")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve("sk-hello"); err == nil {
		t.Fatal("expected error")
	}
}
