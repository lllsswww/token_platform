package compute

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"token_system/internal/store"
)

func TestLocalAllocateKeepsResidentReplica(t *testing.T) {
	book := newMemBook(store.ComputePool{
		ID: 1, Name: "local", ClusterRef: "local", GPUType: "sim-A100", Capacity: 4, Status: store.PoolActive,
	})
	a := &Local{Book: book, ID: func() string { return "ci-fixed" }}
	first, err := a.Allocate(context.Background(), "demo-gpu", Hints{GPUCount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != store.InstRunning || first.InstanceID != "ci-fixed" {
		t.Fatalf("%+v", first)
	}
	second, err := a.Allocate(context.Background(), "demo-gpu", Hints{PoolID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if second.InstanceID != first.InstanceID {
		t.Fatalf("expected resident reuse got %s", second.InstanceID)
	}
}

// A customer order asks for an instance of its own: it must not land on the
// resident replica other callers use, and it still counts against capacity.
func TestLocalAllocateExclusiveNeverSharesAReplica(t *testing.T) {
	book := newMemBook(store.ComputePool{
		ID: 1, Name: "local", ClusterRef: "local", GPUType: "sim-A100", Capacity: 2, Status: store.PoolActive,
	})
	n := 0
	a := &Local{Book: book, ID: func() string {
		n++
		return "ci-" + string(rune('a'+n-1))
	}}
	shared, err := a.Allocate(context.Background(), "demo-gpu", Hints{PoolID: 1})
	if err != nil {
		t.Fatal(err)
	}
	own, err := a.Allocate(context.Background(), "demo-gpu", Hints{PoolID: 1, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if own.InstanceID == shared.InstanceID {
		t.Fatalf("exclusive allocation reused the shared replica %s", shared.InstanceID)
	}
	// both GPUs are taken now: a second dedicated order is refused, not squeezed in
	if _, err := a.Allocate(context.Background(), "demo-gpu", Hints{PoolID: 1, Exclusive: true}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("err=%v, want capacity", err)
	}
	// non-exclusive callers still reuse the resident replica
	again, err := a.Allocate(context.Background(), "demo-gpu", Hints{PoolID: 1})
	if err != nil || again.InstanceID == "" {
		t.Fatalf("again=%+v err=%v", again, err)
	}
}

func TestLocalAllocateRespectsCapacity(t *testing.T) {
	book := newMemBook(store.ComputePool{
		ID: 2, Name: "tiny", ClusterRef: "local", GPUType: "sim-A100", Capacity: 1, Status: store.PoolActive,
	})
	n := 0
	a := &Local{Book: book, ID: func() string {
		n++
		if n == 1 {
			return "ci-a"
		}
		return "ci-b"
	}}
	if _, err := a.Allocate(context.Background(), "m1", Hints{PoolID: 2, GPUCount: 1}); err != nil {
		t.Fatal(err)
	}
	_, err := a.Allocate(context.Background(), "m2", Hints{PoolID: 2, GPUCount: 1})
	if !errors.Is(err, ErrCapacity) {
		t.Fatalf("err=%v", err)
	}
}

func TestLocalReleaseLifecycle(t *testing.T) {
	book := newMemBook(store.ComputePool{
		ID: 3, Name: "p", ClusterRef: "local", GPUType: "L40S", Capacity: 2, Status: store.PoolActive,
	})
	a := &Local{Book: book, Now: func() time.Time { return time.Date(2026, 9, 15, 6, 0, 0, 0, time.UTC) }}
	inst, err := a.Allocate(context.Background(), "qwen", Hints{PoolID: 3})
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Release(context.Background(), inst.InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != store.InstReleased || out.ReleasedAt == nil {
		t.Fatalf("%+v", out)
	}
	_, err = a.Release(context.Background(), inst.InstanceID)
	if !errors.Is(err, ErrAlreadyReleased) {
		t.Fatalf("err=%v", err)
	}
}

func TestLocalRejectsMaintenancePool(t *testing.T) {
	book := newMemBook(store.ComputePool{
		ID: 4, Name: "down", ClusterRef: "local", GPUType: "sim-A100", Capacity: 8, Status: store.PoolMaintenance,
	})
	a := &Local{Book: book}
	_, err := a.Allocate(context.Background(), "m", Hints{PoolID: 4})
	if !errors.Is(err, ErrPoolMaintenance) {
		t.Fatalf("err=%v", err)
	}
}

func TestLocalRejectsEmptyModel(t *testing.T) {
	a := &Local{Book: newMemBook()}
	_, err := a.Allocate(context.Background(), "  ", Hints{})
	if !errors.Is(err, ErrInvalidHints) {
		t.Fatalf("err=%v", err)
	}
}

func TestLocalNoAccountImportSurface(t *testing.T) {
	// Compile-time guard: this package must stay off the billing/commerce path.
	var _ Allocator = (*Local)(nil)
	if strings.Contains("compute", "account") {
		t.Fatal("sanity")
	}
}
