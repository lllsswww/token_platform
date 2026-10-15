package compute

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"token_system/internal/store"

	"github.com/google/uuid"
)

var (
	ErrPoolNotFound     = errors.New("compute pool not found")
	ErrPoolMaintenance  = errors.New("compute pool is in maintenance")
	ErrCapacity         = errors.New("insufficient GPU capacity")
	ErrInstanceNotFound = errors.New("compute instance not found")
	ErrAlreadyReleased  = errors.New("instance already released")
	ErrInvalidHints     = errors.New("invalid allocate hints")
)

type Hints struct {
	PoolID   int64  `json:"pool_id"`
	GPUCount int    `json:"gpu_count"`
	GPUType  string `json:"gpu_type"`
}

type Allocator interface {
	Allocate(ctx context.Context, model string, hints Hints) (store.ComputeInstance, error)
	Release(ctx context.Context, instanceID string) (store.ComputeInstance, error)
	Get(ctx context.Context, instanceID string) (store.ComputeInstance, error)
}

type Book interface {
	GetComputePool(id int64) (store.ComputePool, error)
	FirstActivePool(gpuType string) (store.ComputePool, error)
	UsedGPUs(poolID int64) (int, error)
	GetComputeInstance(id string) (store.ComputeInstance, error)
	FindRunningInstance(poolID int64, model string) (store.ComputeInstance, error)
	FindRunningByModel(model string) (store.ComputeInstance, error)
	InsertComputeInstance(in store.ComputeInstance) error
	SetComputeInstanceStatus(id, status string, started, released *time.Time) error
	TouchComputeLastActive(id string, at time.Time) error
	ListComputeInstances(q store.ComputeInstanceQuery) ([]store.ComputeInstance, error)
	ListComputePools() ([]store.ComputePool, error)
}

// ActiveResourceGuard reports whether a compute instance_id is still bound to a
// non-RELEASED catalog resource_instance (customer order). Used by IdleReaper.
type ActiveResourceGuard interface {
	HasActiveResourceInstance(ctx context.Context, instanceID string) (bool, error)
}

// Local is a single-cluster resident-replica allocator.
// It reserves GPU slots in compute_pool; it does not talk to kube-apiserver.
type Local struct {
	Book Book
	Now  func() time.Time
	ID   func() string
}

var _ Book = (*store.Store)(nil)
var _ Allocator = (*Local)(nil)
var _ ActiveResourceGuard = (*store.Store)(nil)

func (a *Local) now() time.Time {
	if a != nil && a.Now != nil {
		return a.Now().UTC()
	}
	return time.Now().UTC()
}

func (a *Local) newID() string {
	if a != nil && a.ID != nil {
		return a.ID()
	}
	return "ci-" + strings.ReplaceAll(uuid.NewString(), "-", "")
}

func (a *Local) Allocate(ctx context.Context, model string, hints Hints) (store.ComputeInstance, error) {
	_ = ctx
	model = strings.TrimSpace(model)
	if model == "" {
		return store.ComputeInstance{}, fmt.Errorf("%w: model is required", ErrInvalidHints)
	}
	gpuCount := hints.GPUCount
	if gpuCount <= 0 {
		gpuCount = 1
	}
	pool, err := a.pickPool(hints)
	if err != nil {
		return store.ComputeInstance{}, err
	}
	if pool.Status == store.PoolMaintenance {
		return store.ComputeInstance{}, ErrPoolMaintenance
	}
	if existing, err := a.Book.FindRunningInstance(pool.ID, model); err == nil {
		now := a.now()
		_ = a.Book.TouchComputeLastActive(existing.InstanceID, now)
		existing.LastActiveAt = &now
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return store.ComputeInstance{}, err
	}
	used, err := a.Book.UsedGPUs(pool.ID)
	if err != nil {
		return store.ComputeInstance{}, err
	}
	if used+gpuCount > pool.Capacity {
		return store.ComputeInstance{}, fmt.Errorf("%w: used=%d need=%d capacity=%d", ErrCapacity, used, gpuCount, pool.Capacity)
	}
	now := a.now()
	inst := store.ComputeInstance{
		InstanceID:   a.newID(),
		PoolID:       pool.ID,
		PoolName:     pool.Name,
		GPUType:      pool.GPUType,
		Model:        model,
		Status:       store.InstCreating,
		GPUCount:     gpuCount,
		LastActiveAt: &now,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := a.Book.InsertComputeInstance(inst); err != nil {
		return store.ComputeInstance{}, err
	}
	started := now
	if err := a.Book.SetComputeInstanceStatus(inst.InstanceID, store.InstRunning, &started, nil); err != nil {
		_ = a.Book.SetComputeInstanceStatus(inst.InstanceID, store.InstFailed, nil, nil)
		return store.ComputeInstance{}, err
	}
	_ = a.Book.TouchComputeLastActive(inst.InstanceID, now)
	out, err := a.Book.GetComputeInstance(inst.InstanceID)
	if err != nil {
		inst.Status = store.InstRunning
		inst.StartedAt = &started
		return inst, nil
	}
	return out, nil
}

func (a *Local) Release(ctx context.Context, instanceID string) (store.ComputeInstance, error) {
	_ = ctx
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return store.ComputeInstance{}, ErrInstanceNotFound
	}
	inst, err := a.Book.GetComputeInstance(instanceID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.ComputeInstance{}, ErrInstanceNotFound
		}
		return store.ComputeInstance{}, err
	}
	if inst.Status == store.InstReleased {
		return inst, ErrAlreadyReleased
	}
	released := a.now()
	if err := a.Book.SetComputeInstanceStatus(instanceID, store.InstReleased, nil, &released); err != nil {
		return store.ComputeInstance{}, err
	}
	out, err := a.Book.GetComputeInstance(instanceID)
	if err != nil {
		inst.Status = store.InstReleased
		inst.ReleasedAt = &released
		return inst, nil
	}
	return out, nil
}

func (a *Local) Get(ctx context.Context, instanceID string) (store.ComputeInstance, error) {
	_ = ctx
	inst, err := a.Book.GetComputeInstance(strings.TrimSpace(instanceID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.ComputeInstance{}, ErrInstanceNotFound
		}
		return store.ComputeInstance{}, err
	}
	return inst, nil
}

func (a *Local) pickPool(hints Hints) (store.ComputePool, error) {
	if hints.PoolID > 0 {
		p, err := a.Book.GetComputePool(hints.PoolID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ComputePool{}, ErrPoolNotFound
			}
			return store.ComputePool{}, err
		}
		return p, nil
	}
	p, err := a.Book.FirstActivePool(strings.TrimSpace(hints.GPUType))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return store.ComputePool{}, ErrPoolNotFound
		}
		return store.ComputePool{}, err
	}
	return p, nil
}
