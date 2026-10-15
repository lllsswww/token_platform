package compute

import (
	"context"
	"testing"
	"time"

	"token_system/internal/store"
)

func TestShouldIdleReclaimDecision(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	started := now.Add(-10 * time.Minute)
	created := now.Add(-20 * time.Minute)
	last := now.Add(-5 * time.Minute)

	cases := []struct {
		name string
		ttl  int
		inst store.ComputeInstance
		want bool
	}{
		{
			name: "ttl_zero_never",
			ttl:  0,
			inst: store.ComputeInstance{Status: store.InstRunning, LastActiveAt: &last},
			want: false,
		},
		{
			name: "fresh_last_active",
			ttl:  600,
			inst: store.ComputeInstance{Status: store.InstRunning, LastActiveAt: &last},
			want: false,
		},
		{
			name: "stale_last_active",
			ttl:  60,
			inst: store.ComputeInstance{Status: store.InstRunning, LastActiveAt: &last},
			want: true,
		},
		{
			name: "fallback_started_at",
			ttl:  60,
			inst: store.ComputeInstance{Status: store.InstRunning, StartedAt: &started, CreatedAt: created},
			want: true,
		},
		{
			name: "fallback_created_at",
			ttl:  60,
			inst: store.ComputeInstance{Status: store.InstRunning, CreatedAt: created},
			want: true,
		},
		{
			name: "not_running",
			ttl:  60,
			inst: store.ComputeInstance{Status: store.InstCreating, LastActiveAt: &last},
			want: false,
		},
		{
			name: "boundary_exact_ttl",
			ttl:  300,
			inst: store.ComputeInstance{Status: store.InstRunning, LastActiveAt: ptrTime(now.Add(-300 * time.Second))},
			want: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldIdleReclaim(tc.ttl, tc.inst, now)
			if got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestIdleReaperReleasesStaleUnbound(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	book := newMemBook(store.ComputePool{
		ID: 1, Name: "local", ClusterRef: "local", GPUType: "sim-A100",
		Capacity: 4, IdleTTLSec: 120, Status: store.PoolActive,
	})
	stale := now.Add(-10 * time.Minute)
	fresh := now.Add(-30 * time.Second)
	_ = book.InsertComputeInstance(store.ComputeInstance{
		InstanceID: "ci-stale", PoolID: 1, Model: "m1", Status: store.InstRunning,
		GPUCount: 1, LastActiveAt: &stale, CreatedAt: stale,
	})
	_ = book.InsertComputeInstance(store.ComputeInstance{
		InstanceID: "ci-fresh", PoolID: 1, Model: "m2", Status: store.InstRunning,
		GPUCount: 1, LastActiveAt: &fresh, CreatedAt: fresh,
	})
	_ = book.InsertComputeInstance(store.ComputeInstance{
		InstanceID: "ci-bound", PoolID: 1, Model: "m3", Status: store.InstRunning,
		GPUCount: 1, LastActiveAt: &stale, CreatedAt: stale,
	})

	alloc := &Local{Book: book, Now: func() time.Time { return now }}
	reaper := &IdleReaper{
		Book:  book,
		Alloc: alloc,
		Guard: newMemGuard("ci-bound"),
		Now:   func() time.Time { return now },
	}
	n := reaper.Reap(context.Background())
	if n != 1 {
		t.Fatalf("reaped=%d want 1", n)
	}
	staleInst, err := book.GetComputeInstance("ci-stale")
	if err != nil || staleInst.Status != store.InstReleased {
		t.Fatalf("stale=%+v err=%v", staleInst, err)
	}
	freshInst, _ := book.GetComputeInstance("ci-fresh")
	if freshInst.Status != store.InstRunning {
		t.Fatalf("fresh released: %+v", freshInst)
	}
	boundInst, _ := book.GetComputeInstance("ci-bound")
	if boundInst.Status != store.InstRunning {
		t.Fatalf("bound released: %+v", boundInst)
	}
}

func TestIdleReaperSkipsWhenTTLZero(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	book := newMemBook(store.ComputePool{
		ID: 2, Name: "no-reclaim", ClusterRef: "local", GPUType: "sim-A100",
		Capacity: 4, IdleTTLSec: 0, Status: store.PoolActive,
	})
	old := now.Add(-time.Hour)
	_ = book.InsertComputeInstance(store.ComputeInstance{
		InstanceID: "ci-old", PoolID: 2, Model: "m", Status: store.InstRunning,
		GPUCount: 1, LastActiveAt: &old, CreatedAt: old,
	})
	alloc := &Local{Book: book, Now: func() time.Time { return now }}
	reaper := &IdleReaper{Book: book, Alloc: alloc, Now: func() time.Time { return now }}
	if n := reaper.Reap(context.Background()); n != 0 {
		t.Fatalf("reaped=%d", n)
	}
	inst, _ := book.GetComputeInstance("ci-old")
	if inst.Status != store.InstRunning {
		t.Fatalf("%+v", inst)
	}
}

func TestAllocateTouchesLastActive(t *testing.T) {
	t0 := time.Date(2026, 10, 13, 8, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	clock := t0
	book := newMemBook(store.ComputePool{
		ID: 3, Name: "p", ClusterRef: "local", GPUType: "sim-A100", Capacity: 4, Status: store.PoolActive,
	})
	a := &Local{
		Book: book,
		ID:   func() string { return "ci-touch" },
		Now:  func() time.Time { return clock },
	}
	first, err := a.Allocate(context.Background(), "demo", Hints{PoolID: 3})
	if err != nil {
		t.Fatal(err)
	}
	if first.LastActiveAt == nil || !first.LastActiveAt.UTC().Equal(t0) {
		t.Fatalf("first last_active=%v want %v", first.LastActiveAt, t0)
	}
	clock = t1
	second, err := a.Allocate(context.Background(), "demo", Hints{PoolID: 3})
	if err != nil {
		t.Fatal(err)
	}
	if second.InstanceID != first.InstanceID {
		t.Fatalf("expected reuse got %s", second.InstanceID)
	}
	got, _ := book.GetComputeInstance("ci-touch")
	if got.LastActiveAt == nil || !got.LastActiveAt.UTC().Equal(t1) {
		t.Fatalf("reuse last_active=%v want %v", got.LastActiveAt, t1)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
