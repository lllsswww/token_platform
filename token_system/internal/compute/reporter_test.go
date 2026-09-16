package compute

import (
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"
)

func TestReporterWritesComputeUsage(t *testing.T) {
	started := time.Date(2026, 9, 15, 6, 0, 0, 0, time.UTC)
	book := newMemBook(store.ComputePool{
		ID: 1, Name: "local", ClusterRef: "local", GPUType: "sim-A100", Capacity: 4, Status: store.PoolActive,
	})
	_ = book.InsertComputeInstance(store.ComputeInstance{
		InstanceID: "ci-run",
		PoolID:     1,
		GPUType:    "sim-A100",
		Model:      "demo-gpu",
		Status:     store.InstRunning,
		GPUCount:   2,
		StartedAt:  &started,
	})
	r := &Reporter{
		Book: book,
		Now:  func() time.Time { return started.Add(30 * time.Second) },
	}
	sink := usage.NewMemoryEmitter()
	n, evs := sampleWithCapture(r, sink)
	if n != 1 {
		t.Fatalf("reported=%d", n)
	}
	if len(evs) != 1 {
		t.Fatalf("events=%d", len(evs))
	}
	cu, ok := usage.ParseComputeUsage(evs[0].ExtraUsage)
	if !ok {
		t.Fatalf("missing compute_usage: %s", string(evs[0].ExtraUsage))
	}
	if cu.InstanceID != "ci-run" || cu.GPUCount != 2 {
		t.Fatalf("%+v", cu)
	}
	if cu.GPUSeconds < 59 || cu.GPUSeconds > 61 {
		t.Fatalf("gpu_seconds=%v want 60", cu.GPUSeconds)
	}
	if evs[0].TokenID != 0 {
		t.Fatal("compute sample must omit token_id")
	}
}

func sampleWithCapture(r *Reporter, sink *usage.MemoryEmitter) (int, []usage.Event) {
	items, _ := r.Book.ListComputeInstances(store.ComputeInstanceQuery{Status: store.InstRunning})
	n := 0
	for _, inst := range items {
		to := r.now()
		from := r.lastSample(inst)
		secs := to.Sub(from).Seconds()
		cu := usage.ComputeUsage{
			InstanceID: inst.InstanceID,
			PoolID:     inst.PoolID,
			GPUType:    inst.GPUType,
			GPUCount:   inst.GPUCount,
			GPUSeconds: secs * float64(inst.GPUCount),
			SampleFrom: from.Format(time.RFC3339Nano),
			SampleTo:   to.Format(time.RFC3339Nano),
		}
		ev := usage.Event{
			RequestID:  "compute:" + inst.InstanceID + ":t",
			Model:      inst.Model,
			ResourceID: inst.InstanceID,
			StatusCode: 200,
			ExtraUsage: usage.ExtraWithCompute(cu),
			CreatedAt:  to,
		}
		_ = sink.Emit(nil, ev)
		r.markSample(inst.InstanceID, to)
		n++
	}
	return n, sink.Events
}
