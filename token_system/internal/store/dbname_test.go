package store

import "testing"

func TestValidDBName(t *testing.T) {
	if err := validDBName("token_gw"); err != nil {
		t.Fatal(err)
	}
	if err := validDBName(""); err == nil {
		t.Fatal("expected empty name error")
	}
	if err := validDBName("token-gw;drop"); err == nil {
		t.Fatal("expected invalid name error")
	}
}
