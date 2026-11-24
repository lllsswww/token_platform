package inventory

import "strings"

// holdKey groups cards that ApplyGPUHolds treats as one node.
// Model is compared without case, cluster and node exactly, after trim.
type holdKey struct {
	cluster string
	node    string
	model   string
}

func holdKeyOf(h GPUHeld) holdKey {
	return holdKey{
		cluster: strings.TrimSpace(h.ClusterRef),
		node:    strings.TrimSpace(h.NodeName),
		model:   strings.ToLower(strings.TrimSpace(h.Model)),
	}
}

func addHeld(dst map[holdKey]int, rows []GPUHeld) {
	for _, h := range rows {
		if h.GPUs <= 0 {
			continue
		}
		k := holdKeyOf(h)
		dst[k] += h.GPUs
	}
}

// NetGPUHolds is the card count node-level sellable subtracts.
//
// Creating is always held: that pod is not in the collector's allocated count
// yet. Running is held only for the cards the report has not already marked
// allocated on the same cluster, node and model. A running pod is therefore
// not sold short, and a running instance that has no pod (the local allocator,
// whose report still says idle) is still reserved.
//
// Running cards with an empty node name were placed before node-level
// allocation. Allocated cards left over on the named nodes of that cluster
// and model cover them, because ApplyGPUHolds spreads an empty node across
// those same nodes.
func NetGPUHolds(creating, running, allocated []GPUHeld) []GPUHeld {
	c := map[holdKey]int{}
	r := map[holdKey]int{}
	a := map[holdKey]int{}
	addHeld(c, creating)
	addHeld(r, running)
	addHeld(a, allocated)

	seen := map[holdKey]bool{}
	for _, rows := range []map[holdKey]int{c, r, a} {
		for k := range rows {
			seen[k] = true
		}
	}

	leftover := map[holdKey]int{}
	var out []GPUHeld
	for k := range seen {
		if k.node == "" {
			continue
		}
		cover := a[k]
		if cover > r[k] {
			leftover[holdKey{cluster: k.cluster, model: k.model}] += cover - r[k]
		}
		hold := c[k]
		if r[k] > cover {
			hold += r[k] - cover
		}
		if hold > 0 {
			out = append(out, GPUHeld{ClusterRef: k.cluster, NodeName: k.node, Model: k.model, GPUs: hold})
		}
	}
	for k := range seen {
		if k.node != "" {
			continue
		}
		hold := c[k]
		left := leftover[holdKey{cluster: k.cluster, model: k.model}]
		if r[k] > left {
			hold += r[k] - left
		}
		if hold > 0 {
			out = append(out, GPUHeld{ClusterRef: k.cluster, NodeName: "", Model: k.model, GPUs: hold})
		}
	}
	return out
}
