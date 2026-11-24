package compute

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"token_system/internal/inventory"
	"token_system/internal/store"
)

// fakeNodes is the per-node book net of the platform's own instances, built
// the way inventory.DB.GPUHolds does it. Reported Allocated covers running
// cards so they are not held again; with Allocated left at 0, creating and
// running are both held, which is what these fixtures report.
type fakeNodes struct {
	groups []inventory.GPUGroup
	book   *memBook
}

func (f fakeNodes) GPUNodeGroups(context.Context) ([]inventory.GPUGroup, error) {
	sum := inventory.Summary{GPU: inventory.GPUSummary{Groups: append([]inventory.GPUGroup(nil), f.groups...)}}
	var creating, running, allocated []inventory.GPUHeld
	f.book.mu.Lock()
	for _, in := range f.book.inst {
		p := f.book.pools[in.PoolID]
		h := inventory.GPUHeld{ClusterRef: p.ClusterRef, NodeName: in.NodeName, Model: p.GPUType, GPUs: in.GPUCount}
		switch in.Status {
		case store.InstCreating:
			creating = append(creating, h)
		case store.InstRunning:
			running = append(running, h)
		}
	}
	f.book.mu.Unlock()
	for _, g := range f.groups {
		if g.Allocated > 0 {
			allocated = append(allocated, inventory.GPUHeld{
				ClusterRef: g.ClusterRef, NodeName: g.NodeName, Model: g.Model, GPUs: g.Allocated,
			})
		}
	}
	inventory.ApplyGPUHolds(&sum, inventory.NetGPUHolds(creating, running, allocated))
	return sum.GPU.Groups, nil
}

func nodeGroup(cluster, node string, idle int, fresh bool) inventory.GPUGroup {
	return inventory.GPUGroup{ClusterRef: cluster, NodeName: node, Model: "H100", Total: 8, Idle: idle, Sellable: idle, Fresh: fresh}
}

func nodeAllocator(groups []inventory.GPUGroup, pools ...store.ComputePool) (*Local, *memBook) {
	book := newMemBook(pools...)
	n := 0
	var mu sync.Mutex
	return &Local{
		Book: book, Nodes: fakeNodes{groups: groups, book: book}, NodeMode: true,
		ID: func() string { mu.Lock(); defer mu.Unlock(); n++; return fmt.Sprintf("ci-%d", n) },
	}, book
}

func h100Pool(id int64, cluster string, capacity int) store.ComputePool {
	return store.ComputePool{ID: id, Name: fmt.Sprintf("pool-%d", id), ClusterRef: cluster, GPUType: "H100", Capacity: capacity, Status: store.PoolActive}
}

// Two nodes with four idle cards each cannot host an eight-card instance,
// however large the pool's typed capacity is.
func TestNodeModeEightCardsDoNotFitOnTwoHalfNodes(t *testing.T) {
	a, _ := nodeAllocator([]inventory.GPUGroup{nodeGroup("A", "n1", 4, true), nodeGroup("A", "n2", 4, true)}, h100Pool(1, "A", 64))
	_, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 8, Exclusive: true})
	if !errors.Is(err, ErrCapacity) {
		t.Fatalf("err=%v, want capacity", err)
	}
	if errors.Is(err, ErrGPUStale) {
		t.Fatalf("a fresh report must not be reported as stale: %v", err)
	}
}

// The same pool, the same model, a second purchase: with exclusive instances
// every order has its own instance id, so the second purchase neither reuses
// the first one nor collides with it; each lands on a node of its own.
func TestNodeModeSecondPurchaseOfSamePoolAndModel(t *testing.T) {
	a, book := nodeAllocator([]inventory.GPUGroup{nodeGroup("A", "n1", 4, true), nodeGroup("A", "n2", 4, true)}, h100Pool(1, "A", 64))
	first, err := a.Allocate(context.Background(), "llama", Hints{PoolID: 1, GPUCount: 4, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	second, err := a.Allocate(context.Background(), "llama", Hints{PoolID: 1, GPUCount: 4, Exclusive: true})
	if err != nil {
		t.Fatalf("second purchase: %v", err)
	}
	if first.InstanceID == second.InstanceID {
		t.Fatalf("both orders got instance %s", first.InstanceID)
	}
	if first.NodeName == "" || second.NodeName == "" || first.NodeName == second.NodeName {
		t.Fatalf("nodes %q / %q: every order needs its own node here", first.NodeName, second.NodeName)
	}
	if n := len(book.inst); n != 2 {
		t.Fatalf("%d instances recorded, want 2", n)
	}
	// both nodes are full now
	if _, err := a.Allocate(context.Background(), "llama", Hints{PoolID: 1, GPUCount: 1, Exclusive: true}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("third purchase err=%v, want capacity", err)
	}
	// a release gives the cards back
	if _, err := a.Release(context.Background(), first.InstanceID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Allocate(context.Background(), "llama", Hints{PoolID: 1, GPUCount: 4, Exclusive: true}); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestNodeModeStaleReportSellsNothing(t *testing.T) {
	a, book := nodeAllocator([]inventory.GPUGroup{nodeGroup("A", "n1", 8, false)}, h100Pool(1, "A", 8))
	_, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 1, Exclusive: true})
	if !errors.Is(err, ErrGPUStale) || !errors.Is(err, ErrCapacity) {
		t.Fatalf("err=%v, want stale (which is also a capacity error)", err)
	}
	if len(book.inst) != 0 {
		t.Fatal("a refused allocation left an instance behind")
	}
}

func TestNodeModePicksBestFitNode(t *testing.T) {
	a, _ := nodeAllocator([]inventory.GPUGroup{
		nodeGroup("A", "big", 8, true), nodeGroup("A", "small", 2, true),
	}, h100Pool(1, "A", 10))
	small, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 2, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if small.NodeName != "small" {
		t.Fatalf("2 cards went to %q, want small (best fit keeps the big node free)", small.NodeName)
	}
	big, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 8, Exclusive: true})
	if err != nil || big.NodeName != "big" {
		t.Fatalf("8 cards: %+v err=%v, want node big", big, err)
	}
}

func TestNodeModeUsesPoolCapacityWithoutReports(t *testing.T) {
	// the pool's cluster has no GPU reports: the old pool-level rule applies
	a, _ := nodeAllocator([]inventory.GPUGroup{nodeGroup("other", "n1", 8, true)}, h100Pool(1, "A", 2))
	inst, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 2, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.NodeName != "" {
		t.Fatalf("node %q chosen without a report", inst.NodeName)
	}
	if _, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 1, Exclusive: true}); !errors.Is(err, ErrCapacity) {
		t.Fatalf("err=%v, want capacity", err)
	}
}

func TestPoolModeIgnoresReports(t *testing.T) {
	book := newMemBook(h100Pool(1, "A", 8))
	a := &Local{Book: book, Nodes: fakeNodes{groups: []inventory.GPUGroup{nodeGroup("A", "n1", 4, true)}, book: book}}
	inst, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 8, Exclusive: true})
	if err != nil || inst.NodeName != "" {
		t.Fatalf("pool mode must not look at nodes: %+v err=%v", inst, err)
	}
}

func TestClusterHintKeepsAllocationInsideTheCluster(t *testing.T) {
	a, _ := nodeAllocator([]inventory.GPUGroup{
		nodeGroup("A", "a1", 8, true), nodeGroup("B", "b1", 8, true),
	}, h100Pool(1, "A", 8), h100Pool(2, "B", 8))
	inst, err := a.Allocate(context.Background(), "m", Hints{ClusterRef: "B", GPUType: "H100", GPUCount: 4, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.PoolID != 2 || inst.NodeName != "b1" {
		t.Fatalf("landed in pool %d node %q, want pool 2 node b1", inst.PoolID, inst.NodeName)
	}
	// a pinned pool of another cluster is refused, not silently moved
	if _, err := a.Allocate(context.Background(), "m", Hints{ClusterRef: "B", PoolID: 1, GPUCount: 1, Exclusive: true}); !errors.Is(err, ErrInvalidHints) {
		t.Fatalf("err=%v, want invalid hints", err)
	}
	// a cluster without pools is not found
	if _, err := a.Allocate(context.Background(), "m", Hints{ClusterRef: "Z", GPUCount: 1, Exclusive: true}); !errors.Is(err, ErrPoolNotFound) {
		t.Fatalf("err=%v, want pool not found", err)
	}
}

// Concurrent orders must not be given the same cards.
func TestNodeModeConcurrentAllocationsNeverOversell(t *testing.T) {
	a, _ := nodeAllocator([]inventory.GPUGroup{nodeGroup("A", "n1", 4, true), nodeGroup("A", "n2", 4, true)}, h100Pool(1, "A", 8))
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.Allocate(context.Background(), "m", Hints{PoolID: 1, GPUCount: 2, Exclusive: true}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 4 {
		t.Fatalf("%d allocations of 2 cards succeeded over 8 idle cards, want 4", ok)
	}
}

// cluster_ref and node_name survive the HTTP hop between the control plane and
// the compute service: the hint steers the pool, the node comes back.
func TestAllocateOverHTTPCarriesClusterAndNode(t *testing.T) {
	a, book := nodeAllocator([]inventory.GPUGroup{
		nodeGroup("A", "a1", 8, true), nodeGroup("B", "b1", 4, true),
	}, h100Pool(1, "A", 8), h100Pool(2, "B", 4))
	api := &HTTPAPI{Alloc: a, Book: book}
	srv := httptest.NewServer(api.Mux())
	defer srv.Close()
	c := NewClient(srv.URL)
	inst, err := c.Allocate(context.Background(), "m", Hints{ClusterRef: "B", GPUType: "H100", GPUCount: 4, Exclusive: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.PoolID != 2 || inst.NodeName != "b1" {
		t.Fatalf("pool %d node %q, want pool 2 node b1", inst.PoolID, inst.NodeName)
	}
	// a full node comes back as a capacity error the catalog maps to an inventory error
	_, err = c.Allocate(context.Background(), "m", Hints{ClusterRef: "B", GPUType: "H100", GPUCount: 1, Exclusive: true})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "insufficient") {
		t.Fatalf("err=%v, want an insufficient-capacity error", err)
	}
}
