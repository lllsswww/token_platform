package observe

import "testing"

func TestRequestIDReusesSafeIncoming(t *testing.T) {
	got := RequestID("client-req-0001")
	if got != "client-req-0001" {
		t.Fatalf("got %s", got)
	}
}

func TestRequestIDRejectsInjection(t *testing.T) {
	got := RequestID("bad id with space")
	if got == "bad id with space" {
		t.Fatal("must not reuse unsafe id")
	}
	if len(got) < 8 {
		t.Fatal("must mint a new id")
	}
}

func TestRequestIDMintsWhenEmpty(t *testing.T) {
	a := RequestID("")
	b := RequestID("")
	if a == "" || a == b {
		t.Fatal("empty header should mint distinct ids")
	}
}
