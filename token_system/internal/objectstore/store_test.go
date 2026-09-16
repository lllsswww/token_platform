package objectstore

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestObjectKeyTenantPrefix(t *testing.T) {
	key, err := ObjectKey(7, 3, `..\..\secret.txt`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key, "7/kb/3/") {
		t.Fatalf("key=%s", key)
	}
	if strings.Contains(key, "..") {
		t.Fatalf("traversal leaked: %s", key)
	}
	if err := AssertTenantPrefix(key, 7); err != nil {
		t.Fatal(err)
	}
	if err := AssertTenantPrefix(key, 8); err == nil {
		t.Fatal("cross-tenant key must be denied")
	}
}

func TestFSRoundTripAndSigner(t *testing.T) {
	fs := NewFS(t.TempDir())
	key := "1/kb/2/hello.txt"
	if err := fs.Put(context.Background(), key, strings.NewReader("hi"), 2, "text/plain"); err != nil {
		t.Fatal(err)
	}
	rc, obj, err := fs.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	raw, _ := io.ReadAll(rc)
	if string(raw) != "hi" || obj.Size != 2 {
		t.Fatalf("got %q size=%d", raw, obj.Size)
	}
	if _, err := fs.abs("../etc/passwd"); err == nil {
		t.Fatal("expected deny")
	}
	sig := Signer{Secret: []byte("k")}
	exp := time.Now().Add(time.Minute)
	token := sig.Sign(key, exp)
	if err := sig.Verify(key, token, exp); err != nil {
		t.Fatal(err)
	}
	if err := sig.Verify(key, token, time.Now().Add(-time.Minute)); err == nil {
		t.Fatal("expired must fail")
	}
	_ = bytes.NewReader(nil)
}
