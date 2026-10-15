package compute

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"
)

type Reporter struct {
	Book     Book
	Meter    *MeterClient
	Lookup   TenantLookup
	Interval time.Duration
	Now      func() time.Time

	mu     sync.Mutex
	lastAt map[string]time.Time
}

type TenantLookup interface {
	ResourceTenant(ctx context.Context, instanceID string) (tenantID int64, sku string, ok bool)
}

func (r *Reporter) now() time.Time {
	if r != nil && r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *Reporter) every() time.Duration {
	if r != nil && r.Interval > 0 {
		return r.Interval
	}
	return time.Minute
}

func (r *Reporter) Run(ctx context.Context) {
	t := time.NewTicker(r.every())
	defer t.Stop()
	r.Sample(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Sample(ctx)
		}
	}
}

func (r *Reporter) Sample(ctx context.Context) int {
	if r == nil || r.Book == nil {
		return 0
	}
	items, err := r.Book.ListComputeInstances(store.ComputeInstanceQuery{Status: store.InstRunning})
	if err != nil {
		log.Printf("compute sample list: %v", err)
		return 0
	}
	n := 0
	now := r.now()
	for _, inst := range items {
		_ = r.Book.TouchComputeLastActive(inst.InstanceID, now)
		if err := r.reportOne(ctx, inst); err != nil {
			log.Printf("compute sample instance=%s: %v", inst.InstanceID, err)
			continue
		}
		n++
	}
	return n
}

func (r *Reporter) reportOne(ctx context.Context, inst store.ComputeInstance) error {
	to := r.now()
	from := r.lastSample(inst)
	if !from.Before(to) {
		return nil
	}
	secs := to.Sub(from).Seconds()
	if secs <= 0 {
		return nil
	}
	gpuSeconds := secs * float64(inst.GPUCount)
	cu := usage.ComputeUsage{
		InstanceID: inst.InstanceID,
		PoolID:     inst.PoolID,
		GPUType:    inst.GPUType,
		GPUCount:   inst.GPUCount,
		GPUSeconds: gpuSeconds,
		SampleFrom: from.Format(time.RFC3339Nano),
		SampleTo:   to.Format(time.RFC3339Nano),
	}
	ev := usage.Event{
		SchemaVersion: usage.SchemaVersion,
		RequestID:     fmt.Sprintf("compute:%s:%d", inst.InstanceID, to.UnixNano()),
		TenantID:      0,
		TokenID:       0,
		Model:         inst.Model,
		ResourceID:    inst.InstanceID,
		StatusCode:    200,
		ExtraUsage:    usage.ExtraWithCompute(cu),
		CreatedAt:     to,
	}
	if r.Lookup != nil {
		if tenantID, sku, ok := r.Lookup.ResourceTenant(ctx, inst.InstanceID); ok {
			ev.TenantID = tenantID
			ev.SKUCode = sku
		}
	}
	if r.Meter != nil {
		if err := r.Meter.Report(ctx, ev); err != nil {
			return err
		}
	}
	r.markSample(inst.InstanceID, to)
	return nil
}

func (r *Reporter) lastSample(inst store.ComputeInstance) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastAt == nil {
		r.lastAt = map[string]time.Time{}
	}
	if t, ok := r.lastAt[inst.InstanceID]; ok {
		return t
	}
	if inst.StartedAt != nil && !inst.StartedAt.IsZero() {
		return inst.StartedAt.UTC()
	}
	return r.now()
}

func (r *Reporter) markSample(id string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.lastAt == nil {
		r.lastAt = map[string]time.Time{}
	}
	r.lastAt[id] = at
}
