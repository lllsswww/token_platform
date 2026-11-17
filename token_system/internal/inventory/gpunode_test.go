package inventory

import "testing"

func nodeSummary() Summary {
	return Summary{GPU: GPUSummary{Groups: []GPUGroup{
		{ClusterRef: "A", NodeName: "n1", Model: "H100", Total: 8, Idle: 4, Sellable: 4, Fresh: true},
		{ClusterRef: "A", NodeName: "n2", Model: "H100", Total: 8, Idle: 4, Sellable: 4, Fresh: true},
		{ClusterRef: "B", NodeName: "m1", Model: "H100", Total: 8, Idle: 8, Sellable: 8, Fresh: false},
	}}}
}

// Two nodes with four idle cards each cannot host an eight-card instance:
// the cards are not on one node (D11).
func TestNodesUnitsAreCountedPerNode(t *testing.T) {
	sum := nodeSummary()
	ApplyGPUHolds(&sum, nil)
	nodes := NodesOf(sum.GPU.Groups, "A", "h100")
	if !nodes.Covered || !nodes.Fresh {
		t.Fatalf("cluster A should be covered and fresh: %+v", nodes)
	}
	if got := nodes.Units(8); got != 0 {
		t.Fatalf("8 cards over 4+4 idle = %d units, want 0", got)
	}
	if got := nodes.Units(4); got != 2 {
		t.Fatalf("4 cards over 4+4 idle = %d units, want 2", got)
	}
	if got := nodes.Units(2); got != 4 {
		t.Fatalf("2 cards over 4+4 idle = %d units, want 4", got)
	}
	if got := nodes.MaxSellable(); got != 4 {
		t.Fatalf("max sellable = %d, want 4", got)
	}
}

func TestStaleNodesSellNothing(t *testing.T) {
	sum := nodeSummary()
	ApplyGPUHolds(&sum, nil)
	nodes := NodesOf(sum.GPU.Groups, "B", "H100")
	if !nodes.Covered || nodes.Fresh {
		t.Fatalf("cluster B is reported but stale: %+v", nodes)
	}
	if got := nodes.Units(1); got != 0 {
		t.Fatalf("a stale node sold %d units, want 0", got)
	}
	if _, ok := nodes.PickNode(1); ok {
		t.Fatal("a stale node must not be picked")
	}
	if NodesOf(sum.GPU.Groups, "C", "H100").Covered {
		t.Fatal("a cluster without reports is not covered")
	}
}

func TestHeldCardsAreSubtractedPerNode(t *testing.T) {
	sum := nodeSummary()
	ApplyGPUHolds(&sum, []GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "h100", GPUs: 3}})
	g := sum.GPU.Groups
	if g[0].Held != 3 || g[0].Sellable != 1 {
		t.Fatalf("n1 held/sellable = %d/%d, want 3/1", g[0].Held, g[0].Sellable)
	}
	if g[1].Sellable != 4 {
		t.Fatalf("n2 sellable = %d, want 4", g[1].Sellable)
	}
	if sum.GPU.Sellable != 5 {
		t.Fatalf("total sellable = %d, want 5 (stale cluster B counts 0)", sum.GPU.Sellable)
	}
	// Held never makes sellable negative.
	ApplyGPUHolds(&sum, []GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 9}})
	if sum.GPU.Groups[0].Sellable != 0 {
		t.Fatalf("over-held node sellable = %d, want 0", sum.GPU.Groups[0].Sellable)
	}
}

// Instances placed before node-level allocation have no node: their cards are
// spread over the cluster's nodes of the same model instead of being ignored.
func TestUnplacedHeldIsSpreadInsideItsCluster(t *testing.T) {
	sum := nodeSummary()
	ApplyGPUHolds(&sum, []GPUHeld{{ClusterRef: "A", Model: "H100", GPUs: 6}})
	g := sum.GPU.Groups
	if g[0].Held != 4 || g[1].Held != 2 {
		t.Fatalf("spread = %d/%d, want 4/2", g[0].Held, g[1].Held)
	}
	if g[2].Held != 0 {
		t.Fatalf("another cluster's node was charged: %d", g[2].Held)
	}
	if sum.GPU.Sellable != 2 {
		t.Fatalf("total sellable = %d, want 2", sum.GPU.Sellable)
	}
}

func TestPickNodeIsBestFit(t *testing.T) {
	nodes := GPUNodes{Covered: true, Fresh: true, Nodes: []GPUGroup{
		{NodeName: "big", Sellable: 8, Fresh: true},
		{NodeName: "mid-b", Sellable: 4, Fresh: true},
		{NodeName: "mid-a", Sellable: 4, Fresh: true},
	}}
	got, ok := nodes.PickNode(2)
	if !ok || got.NodeName != "mid-a" {
		t.Fatalf("pick 2 = %q ok=%v, want mid-a (smallest fit, name order)", got.NodeName, ok)
	}
	got, ok = nodes.PickNode(8)
	if !ok || got.NodeName != "big" {
		t.Fatalf("pick 8 = %q ok=%v, want big", got.NodeName, ok)
	}
	if _, ok := nodes.PickNode(9); ok {
		t.Fatal("nothing fits 9 cards")
	}
}
