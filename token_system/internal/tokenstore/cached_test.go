package tokenstore

import (
	"context"
	"testing"
)

func TestTenantAdmitted(t *testing.T) {
	if !TenantAdmitted(TenantActive) || !TenantAdmitted(TenantGracePeriod) || !TenantAdmitted("") {
		t.Fatal("active/grace must pass")
	}
	if TenantAdmitted(TenantSuspended) || TenantAdmitted(TenantDisabled) || TenantAdmitted("archived") {
		t.Fatal("suspended/disabled/archived must not pass")
	}
}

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

func TestCachedBlacklistBeforeSource(t *testing.T) {
	src := NewMemory()
	cache := NewMemory()
	st := NewCached(src, cache, nil)
	hash := "deadbeef"
	src.Put(hash, Record{TokenID: 1, TenantID: 2, Status: StatusActive, TenantStatus: TenantActive})
	if _, err := st.GetByHash(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	if err := cache.MarkBlacklisted(context.Background(), hash, "", 0); err != nil {
		t.Fatal(err)
	}
	rec, err := st.GetByHash(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Blacklisted {
		t.Fatalf("want blacklisted before cache hit, got %+v", rec)
	}
}

func TestDropDoesNotMarkRevoked(t *testing.T) {
	src := NewMemory()
	cache := NewMemory()
	st := NewCached(src, cache, nil)
	hash := "xyz"
	src.Put(hash, Record{TokenID: 1, TenantID: 2, Status: StatusFrozen, TenantStatus: TenantActive})
	if _, err := st.GetByHash(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	if err := st.Drop(context.Background(), hash); err != nil {
		t.Fatal(err)
	}
	src.Put(hash, Record{TokenID: 1, TenantID: 2, Status: StatusActive, TenantStatus: TenantActive})
	rec, err := st.GetByHash(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != StatusActive {
		t.Fatalf("unfreeze after drop should reload active, got %+v", rec)
	}
}

func TestMemoryMiss(t *testing.T) {
	m := NewMemory()
	_, err := m.GetByHash(context.Background(), "missing")
	if err != ErrNotFound {
		t.Fatalf("err=%v", err)
	}
}
