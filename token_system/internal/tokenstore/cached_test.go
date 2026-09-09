package tokenstore

import (
	"context"
	"testing"
)

func TestCachedRevokeBeatsStaleSource(t *testing.T) {
	src := NewMemory()
	cache := NewMemory()
	st := NewCached(src, cache, nil)
	hash := "abc"
	src.Put(hash, Record{TokenID: 1, TenantID: 2, Status: StatusActive, TenantStatus: TenantActive})

	rec, err := st.GetByHash(context.Background(), hash)
	if err != nil || rec.Status != StatusActive {
		t.Fatalf("rec=%+v err=%v", rec, err)
	}
	if err := st.Invalidate(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	rec, err = st.GetByHash(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusRevoked {
		t.Fatalf("want revoked, got %+v", rec)
	}
}

func TestMemoryMiss(t *testing.T) {
	m := NewMemory()
	_, err := m.GetByHash(context.Background(), "missing")
	if err != ErrNotFound {
		t.Fatalf("err=%v", err)
	}
}
