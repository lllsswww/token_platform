package inventory

import "testing"

func heldGPUs(rows []GPUHeld, cluster, node, model string) int {
	n := 0
	for _, h := range rows {
		if h.ClusterRef == cluster && h.NodeName == node && h.Model == model {
			n += h.GPUs
		}
	}
	return n
}

func TestRunningCardsAlreadyAllocatedAreNotHeldAgain(t *testing.T) {
	// The collector has already counted the running pod. Holding it again
	// would sell the same card short.
	got := NetGPUHolds(
		nil,
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 1}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "h100", GPUs: 1}},
	)
	if heldGPUs(got, "A", "n1", "h100") != 0 || len(got) != 0 {
		t.Fatalf("running+allocated held %+v, want nothing", got)
	}
}

func TestCreatingIsHeldWhileThePodIsNotAllocatedYet(t *testing.T) {
	got := NetGPUHolds(
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 2}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 4}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 4}},
	)
	if heldGPUs(got, "A", "n1", "h100") != 2 {
		t.Fatalf("holds %+v, want 2 creating cards", got)
	}
}

func TestLocalRunningInstanceIsStillHeldWhenNothingIsAllocated(t *testing.T) {
	got := NetGPUHolds(
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 1}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 4}},
		nil,
	)
	if heldGPUs(got, "A", "n1", "h100") != 5 {
		t.Fatalf("holds %+v, want creating 1 plus running 4", got)
	}
}

func TestUnplacedRunningIsCoveredByLeftoverAllocated(t *testing.T) {
	got := NetGPUHolds(
		nil,
		[]GPUHeld{{ClusterRef: "A", Model: "H100", GPUs: 4}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 4}},
	)
	if len(got) != 0 {
		t.Fatalf("unplaced running covered by allocated on the same model: %+v", got)
	}
}

func TestApplyHoldsDoesNotSubtractAllocatedRunningFromIdle(t *testing.T) {
	sum := Summary{GPU: GPUSummary{Groups: []GPUGroup{
		{ClusterRef: "A", NodeName: "n1", Model: "H100", Idle: 7, Allocated: 1, Fresh: true},
	}}}
	held := NetGPUHolds(
		nil,
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 1}},
		[]GPUHeld{{ClusterRef: "A", NodeName: "n1", Model: "H100", GPUs: 1}},
	)
	ApplyGPUHolds(&sum, held)
	if sum.GPU.Groups[0].Sellable != 7 {
		t.Fatalf("sellable %d, want 7 idle cards; the running pod is already allocated", sum.GPU.Groups[0].Sellable)
	}
}
