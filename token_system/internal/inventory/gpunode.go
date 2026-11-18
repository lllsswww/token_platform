package inventory

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// Node-level GPU accounting (batch 1G, GPU_ALLOCATION=node).
//
// A GPU instance is a set of whole cards that must sit on one node, so the
// number of instances a cluster can still sell is not "idle cards / cards per
// instance" but the sum over nodes of floor(node sellable / cards per
// instance). A node's sellable cards are the idle cards its collector reported
// (zero once the report is stale) minus the cards the platform has already
// handed to instances placed on that node (Held): the platform's own
// instances are not visible in the cluster until a real workload runs, so they
// are subtracted here. Once a Kubernetes provider turns those cards into
// "allocated" in the report, Held for running instances must stop counting
// (see §12, batch 5), or the same card would be subtracted twice.

// GPUHeld is the number of cards the platform has given to instances on one
// node. NodeName is empty for instances that were placed at pool level (before
// node-level allocation existed); their cards are spread over the nodes of the
// same cluster and model by ApplyGPUHolds.
type GPUHeld struct {
	ClusterRef string
	NodeName   string
	Model      string
	GPUs       int
}

// ApplyGPUHolds subtracts held cards from the node groups of a summary and
// recomputes Held and Sellable of every group and the total. A group that is
// not fresh stays at zero sellable: an old observation sells nothing.
func ApplyGPUHolds(sum *Summary, held []GPUHeld) {
	if sum == nil {
		return
	}
	groups := sum.GPU.Groups
	for i := range groups {
		groups[i].Held = 0
	}
	var unplaced []GPUHeld
	for _, h := range held {
		if h.GPUs <= 0 {
			continue
		}
		if strings.TrimSpace(h.NodeName) == "" {
			unplaced = append(unplaced, h)
			continue
		}
		for i := range groups {
			g := &groups[i]
			if g.ClusterRef == strings.TrimSpace(h.ClusterRef) && g.NodeName == strings.TrimSpace(h.NodeName) && strings.EqualFold(g.Model, strings.TrimSpace(h.Model)) {
				g.Held += h.GPUs
				break
			}
		}
	}
	// Groups are sorted by (cluster, node, model), so the spread is deterministic.
	for _, h := range unplaced {
		left := h.GPUs
		for i := range groups {
			g := &groups[i]
			if left == 0 {
				break
			}
			if g.ClusterRef != strings.TrimSpace(h.ClusterRef) || !strings.EqualFold(g.Model, strings.TrimSpace(h.Model)) {
				continue
			}
			room := g.Idle - g.Held
			if room <= 0 {
				continue
			}
			take := left
			if take > room {
				take = room
			}
			g.Held += take
			left -= take
		}
	}
	sum.GPU.Sellable = 0
	for i := range groups {
		g := &groups[i]
		g.Sellable = 0
		if g.Fresh {
			if n := g.Idle - g.Held; n > 0 {
				g.Sellable = n
			}
		}
		sum.GPU.Sellable += g.Sellable
	}
}

// GPUNodes is what the reports say about one cluster and GPU model.
type GPUNodes struct {
	// Covered is true when at least one card of the model was ever reported
	// for the cluster. Only then does node-level accounting replace the pool's
	// hand-typed capacity.
	Covered bool
	// Fresh is true when at least one node group was observed within MaxAge.
	Fresh bool
	// Nodes are the groups of that cluster and model, in node order.
	Nodes []GPUGroup
}

// NodesOf selects the node groups of one cluster and GPU model (model compared
// without case, cluster exactly, like reconcilePools).
func NodesOf(groups []GPUGroup, cluster, model string) GPUNodes {
	cluster = strings.TrimSpace(cluster)
	model = strings.TrimSpace(model)
	out := GPUNodes{}
	for _, g := range groups {
		if g.ClusterRef != cluster || !strings.EqualFold(g.Model, model) {
			continue
		}
		out.Covered = true
		if g.Fresh {
			out.Fresh = true
		}
		out.Nodes = append(out.Nodes, g)
	}
	return out
}

// Units is how many instances of need cards the nodes can still take:
// the sum over nodes of floor(sellable / need).
func (n GPUNodes) Units(need int) int {
	if need <= 0 {
		need = 1
	}
	total := 0
	for _, g := range n.Nodes {
		total += g.Sellable / need
	}
	return total
}

// MaxSellable is the largest sellable card count of any single node, used to
// explain why an instance of need cards does not fit anywhere.
func (n GPUNodes) MaxSellable() int {
	best := 0
	for _, g := range n.Nodes {
		if g.Sellable > best {
			best = g.Sellable
		}
	}
	return best
}

// PickNode chooses the node an instance of need cards goes to: the node with
// the fewest sellable cards that still fits (best fit keeps big nodes free for
// big instances), ties broken by node name. ok is false when no node fits.
func (n GPUNodes) PickNode(need int) (GPUGroup, bool) {
	if need <= 0 {
		need = 1
	}
	var best GPUGroup
	found := false
	for _, g := range n.Nodes {
		if g.Sellable < need {
			continue
		}
		if !found || g.Sellable < best.Sellable || (g.Sellable == best.Sellable && g.NodeName < best.NodeName) {
			best = g
			found = true
		}
	}
	return best, found
}

// GPUHolds reads the cards currently held by creating and running instances,
// per cluster, node and GPU model. The cluster and model come from the
// instance's pool.
//
// Both statuses are deducted on purpose while provisioning is still the local
// allocator: a running instance is not visible in the collector's allocated
// count. When a real cluster agent reports those pods inside allocated,
// counting "running" here as well sells the same card short. That switch is
// part of turning the real provider on, not of the task-queue proof. See
// docs/cluster-agent.md.
func (d *DB) GPUHolds(ctx context.Context) ([]GPUHeld, error) {
	if d == nil || d.SQL == nil {
		return nil, fmt.Errorf("inventory db is not configured")
	}
	rows, err := d.SQL.QueryContext(ctx, `
		SELECT p.cluster_ref, i.node_name, p.gpu_type, SUM(i.gpu_count)
		FROM compute_instance i
		JOIN compute_pool p ON p.id = i.pool_id
		WHERE i.status IN ('creating', 'running')
		GROUP BY p.cluster_ref, i.node_name, p.gpu_type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GPUHeld
	for rows.Next() {
		var h GPUHeld
		if err := rows.Scan(&h.ClusterRef, &h.NodeName, &h.Model, &h.GPUs); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// GPUNodeGroups returns the per-node GPU groups with the platform's own
// instances subtracted. It is what node-level allocation and the node-level
// stock view read.
func (d *DB) GPUNodeGroups(ctx context.Context) ([]GPUGroup, error) {
	if d == nil || d.SQL == nil {
		return nil, fmt.Errorf("inventory db is not configured")
	}
	devices, err := d.loadGPU(ctx, d.SQL)
	if err != nil {
		return nil, err
	}
	sum := Summary{GPU: summarizeGPUs(devices, d.now(), d.maxAge())}
	held, err := d.GPUHolds(ctx)
	if err != nil {
		return nil, err
	}
	ApplyGPUHolds(&sum, held)
	sort.SliceStable(sum.GPU.Groups, func(i, j int) bool {
		a, b := sum.GPU.Groups[i], sum.GPU.Groups[j]
		return lessKey(a.ClusterRef, b.ClusterRef, a.NodeName, b.NodeName, a.Model, b.Model)
	})
	return sum.GPU.Groups, nil
}
