package compute

import (
	"context"
	"log"
	"time"

	"token_system/internal/store"
)

// IdleReaper releases resident GPU instances whose last activity exceeds the
// pool's idle_ttl_sec. idle_ttl_sec=0 disables reclaim for that pool.
// Instances still bound to a non-RELEASED catalog resource_instance are skipped.
type IdleReaper struct {
	Book     Book
	Alloc    Allocator
	Guard    ActiveResourceGuard
	Interval time.Duration
	Now      func() time.Time
}

func (r *IdleReaper) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *IdleReaper) every() time.Duration {
	if r != nil && r.Interval > 0 {
		return r.Interval
	}
	return 30 * time.Second
}

func (r *IdleReaper) Run(ctx context.Context) {
	t := time.NewTicker(r.every())
	defer t.Stop()
	r.Reap(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Reap(ctx)
		}
	}
}

// Reap scans running instances and Releases those that ShouldIdleReclaim.
func (r *IdleReaper) Reap(ctx context.Context) int {
	if r == nil || r.Book == nil || r.Alloc == nil {
		return 0
	}
	pools, err := r.Book.ListComputePools()
	if err != nil {
		log.Printf("idle reaper list pools: %v", err)
		return 0
	}
	ttlByPool := make(map[int64]int, len(pools))
	for _, p := range pools {
		ttlByPool[p.ID] = p.IdleTTLSec
	}
	items, err := r.Book.ListComputeInstances(store.ComputeInstanceQuery{Status: store.InstRunning})
	if err != nil {
		log.Printf("idle reaper list instances: %v", err)
		return 0
	}
	now := r.now()
	n := 0
	for _, inst := range items {
		ttl := ttlByPool[inst.PoolID]
		if !ShouldIdleReclaim(ttl, inst, now) {
			continue
		}
		if r.Guard != nil {
			bound, err := r.Guard.HasActiveResourceInstance(ctx, inst.InstanceID)
			if err != nil {
				log.Printf("idle reaper guard instance=%s: %v", inst.InstanceID, err)
				continue
			}
			if bound {
				continue
			}
		}
		if _, err := r.Alloc.Release(ctx, inst.InstanceID); err != nil {
			log.Printf("idle reaper release instance=%s: %v", inst.InstanceID, err)
			continue
		}
		n++
	}
	return n
}

// ShouldIdleReclaim is the pure decision for whether an instance is past its pool idle TTL.
// last_active_at is preferred; falls back to started_at, then created_at.
func ShouldIdleReclaim(idleTTLSec int, inst store.ComputeInstance, now time.Time) bool {
	if idleTTLSec <= 0 {
		return false
	}
	if inst.Status != store.InstRunning {
		return false
	}
	anchor := instanceActiveAt(inst)
	if anchor.IsZero() {
		return false
	}
	return !anchor.After(now.Add(-time.Duration(idleTTLSec) * time.Second))
}

func instanceActiveAt(inst store.ComputeInstance) time.Time {
	if inst.LastActiveAt != nil && !inst.LastActiveAt.IsZero() {
		return inst.LastActiveAt.UTC()
	}
	if inst.StartedAt != nil && !inst.StartedAt.IsZero() {
		return inst.StartedAt.UTC()
	}
	return inst.CreatedAt.UTC()
}
