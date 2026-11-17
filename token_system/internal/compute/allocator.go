package compute

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"token_system/internal/inventory"
	"token_system/internal/redact"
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
	// ErrGPUStale wraps ErrCapacity: node-level accounting found reports for the
	// pool, but none of them is fresh, so nothing on it can be sold. It is not a
	// sell-out, and callers can tell the two apart.
	ErrGPUStale = fmt.Errorf("%w: GPU report is stale", ErrCapacity)
)

type Hints struct {
	PoolID   int64  `json:"pool_id"`
	GPUCount int    `json:"gpu_count"`
	GPUType  string `json:"gpu_type"`
	// Exclusive asks for an instance of its own. A customer order is a
	// dedicated deployment (as on the popular token platforms): it must never
	// share a resident replica that serves other callers, because releasing
	// the order would stop the shared one. Gateway warm-up leaves it false and
	// keeps reusing the resident replica.
	Exclusive bool `json:"exclusive,omitempty"`
	// ClusterRef pins the placement to one cluster (batch 1G: every resource of
	// an order lives in one cluster). Empty keeps the old pick-by-pool behaviour.
	ClusterRef string `json:"cluster_ref,omitempty"`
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
	// Nodes and NodeMode turn on node-level placement (GPU_ALLOCATION=node):
	// when the pool's cluster and GPU model are covered by reports, an instance
	// goes to one node with enough idle cards instead of being counted against
	// the pool's capacity. Pools without reports keep the pool-level rule.
	Nodes    GPUNodeBook
	NodeMode bool

	// mu serializes check-and-insert so two requests cannot pick the same cards.
	mu sync.Mutex
}

// GPUNodeBook is the per-node view of reported GPUs, net of the platform's own
// instances. *inventory.DB and *inventory.Memory implement it.
type GPUNodeBook interface {
	GPUNodeGroups(ctx context.Context) ([]inventory.GPUGroup, error)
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
	model = strings.TrimSpace(model)
	if model == "" {
		return store.ComputeInstance{}, fmt.Errorf("%w: model is required", ErrInvalidHints)
	}
	gpuCount := hints.GPUCount
	if gpuCount <= 0 {
		gpuCount = 1
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	pool, err := a.pickPool(hints)
	if err != nil {
		return store.ComputeInstance{}, err
	}
	if pool.Status == store.PoolMaintenance {
		return store.ComputeInstance{}, ErrPoolMaintenance
	}
	if !hints.Exclusive {
		if existing, err := a.Book.FindRunningInstance(pool.ID, model); err == nil {
			now := a.now()
			_ = a.Book.TouchComputeLastActive(existing.InstanceID, now)
			existing.LastActiveAt = &now
			return existing, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return store.ComputeInstance{}, err
		}
	}
	node, placed, err := a.placeOnNode(ctx, pool, gpuCount)
	if err != nil {
		return store.ComputeInstance{}, err
	}
	if !placed {
		used, err := a.Book.UsedGPUs(pool.ID)
		if err != nil {
			return store.ComputeInstance{}, err
		}
		if used+gpuCount > pool.Capacity {
			return store.ComputeInstance{}, fmt.Errorf("%w: used=%d need=%d capacity=%d", ErrCapacity, used, gpuCount, pool.Capacity)
		}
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
		NodeName:     node,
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

// placeOnNode picks the node for an instance of gpuCount cards. placed is false
// when node-level placement does not apply (it is off, or no report covers the
// pool's cluster and GPU model), in which case the caller uses the pool's
// capacity as before.
func (a *Local) placeOnNode(ctx context.Context, pool store.ComputePool, gpuCount int) (node string, placed bool, err error) {
	if !a.NodeMode || a.Nodes == nil {
		return "", false, nil
	}
	groups, err := a.Nodes.GPUNodeGroups(ctx)
	if err != nil {
		return "", false, err
	}
	nodes := inventory.NodesOf(groups, pool.ClusterRef, pool.GPUType)
	if !nodes.Covered {
		return "", false, nil
	}
	if !nodes.Fresh {
		return "", false, fmt.Errorf("%w%spool %s (cluster %s, %s)", ErrGPUStale, redact.DetailMark, pool.Name, pool.ClusterRef, pool.GPUType)
	}
	g, ok := nodes.PickNode(gpuCount)
	if !ok {
		return "", false, fmt.Errorf("%w: need %d cards on one node%sthe best node of cluster %s has %d sellable %s",
			ErrCapacity, gpuCount, redact.DetailMark, pool.ClusterRef, nodes.MaxSellable(), pool.GPUType)
	}
	return g.NodeName, true, nil
}

func (a *Local) pickPool(hints Hints) (store.ComputePool, error) {
	cluster := strings.TrimSpace(hints.ClusterRef)
	if hints.PoolID > 0 {
		p, err := a.Book.GetComputePool(hints.PoolID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return store.ComputePool{}, ErrPoolNotFound
			}
			return store.ComputePool{}, err
		}
		if cluster != "" && !strings.EqualFold(strings.TrimSpace(p.ClusterRef), cluster) {
			return store.ComputePool{}, fmt.Errorf("%w: the pool is not in the requested cluster%spool %d is in cluster %s, not %s", ErrInvalidHints, redact.DetailMark, p.ID, p.ClusterRef, cluster)
		}
		return p, nil
	}
	if cluster != "" {
		return a.pickPoolIn(cluster, strings.TrimSpace(hints.GPUType))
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

// pickPoolIn is FirstActivePool restricted to one cluster: the first active
// pool of the GPU type, else the first active pool of the cluster.
func (a *Local) pickPoolIn(cluster, gpuType string) (store.ComputePool, error) {
	pools, err := a.Book.ListComputePools()
	if err != nil {
		return store.ComputePool{}, err
	}
	var fallback *store.ComputePool
	for i := range pools {
		p := pools[i]
		if p.Status != store.PoolActive || !strings.EqualFold(strings.TrimSpace(p.ClusterRef), cluster) {
			continue
		}
		if gpuType != "" && strings.EqualFold(strings.TrimSpace(p.GPUType), gpuType) {
			return p, nil
		}
		if fallback == nil || p.ID < fallback.ID {
			fallback = &pools[i]
		}
	}
	if fallback == nil {
		return store.ComputePool{}, ErrPoolNotFound
	}
	return *fallback, nil
}
