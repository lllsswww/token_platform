package collector

import (
	"fmt"
	"sort"
	"strings"

	"token_system/internal/inventory"
)

// MapGPUs turns one successful DCGM plus Node/Pod read into inventory cards.
//
// Status, first match wins:
//   - no matching node, node NotReady, or a non-zero XID → unhealthy
//   - DCGM utilization above zero → allocated
//   - still short of the GPUs requested by Running/Pending pods on that node → allocated
//   - node cordoned or drained → draining
//   - otherwise idle
//
// Utilization above the pod demand stays allocated: something is on that card.
// A card is never given a MIG profile.
func MapGPUs(cards []Card, nodes []Node, pods []Pod, overrides map[string]string) ([]GPU, error) {
	if err := checkCards(cards); err != nil {
		return nil, err
	}
	index, err := indexNodes(nodes)
	if err != nil {
		return nil, err
	}
	demand, err := demandByNode(pods, index)
	if err != nil {
		return nil, err
	}

	type item struct {
		gpu       GPU
		unhealthy bool
		busy      bool
		unsched   bool
		node      string
	}
	items := make([]item, 0, len(cards))
	for _, c := range cards {
		model := MapModel(c.ModelName, overrides)
		if model == "" {
			return nil, fmt.Errorf("gpu %s has an empty model", c.UUID)
		}
		node, ok, err := resolve(c.Hostname, index)
		if err != nil {
			return nil, err
		}
		it := item{gpu: GPU{
			UUID:       strings.TrimSpace(c.UUID),
			Model:      model,
			MemoryGB:   MemoryGB(c.MemoryMiB),
			MIGProfile: "",
		}}
		if !ok {
			it.gpu.NodeName = strings.TrimSpace(c.Hostname)
			it.gpu.Status = inventory.GPUUnhealthy
			it.unhealthy = true
			items = append(items, it)
			continue
		}
		it.gpu.NodeName = node.Name
		it.node = node.Name
		it.unsched = node.Unschedulable
		switch {
		case !node.Ready || c.XID != 0:
			it.gpu.Status = inventory.GPUUnhealthy
			it.unhealthy = true
		case c.UtilKnown && c.Util > 0:
			it.busy = true
		}
		items = append(items, it)
	}

	byNode := map[string][]int{}
	for i, it := range items {
		if it.unhealthy || it.node == "" {
			continue
		}
		byNode[it.node] = append(byNode[it.node], i)
	}
	for node, idxs := range byNode {
		sort.Slice(idxs, func(a, b int) bool {
			return items[idxs[a]].gpu.UUID < items[idxs[b]].gpu.UUID
		})
		busy := 0
		for _, i := range idxs {
			if items[i].busy {
				items[i].gpu.Status = inventory.GPUAllocated
				busy++
			}
		}
		left := demand[node] - busy
		if left < 0 {
			left = 0
		}
		for _, i := range idxs {
			if left == 0 {
				break
			}
			if items[i].gpu.Status == inventory.GPUAllocated {
				continue
			}
			items[i].gpu.Status = inventory.GPUAllocated
			left--
		}
		for _, i := range idxs {
			if items[i].gpu.Status == inventory.GPUAllocated {
				continue
			}
			if items[i].unsched {
				items[i].gpu.Status = inventory.GPUDraining
			} else {
				items[i].gpu.Status = inventory.GPUIdle
			}
		}
	}

	out := make([]GPU, len(items))
	for i, it := range items {
		out[i] = it.gpu
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NodeName != out[j].NodeName {
			return out[i].NodeName < out[j].NodeName
		}
		return out[i].UUID < out[j].UUID
	})
	return out, nil
}

func checkCards(cards []Card) error {
	seen := map[string]bool{}
	for _, c := range cards {
		id := strings.TrimSpace(c.UUID)
		if id == "" {
			return fmt.Errorf("dcgm series is missing UUID")
		}
		if seen[id] {
			return fmt.Errorf("dcgm reported %s twice", id)
		}
		seen[id] = true
		if strings.TrimSpace(c.ModelName) == "" {
			return fmt.Errorf("gpu %s is missing modelName", id)
		}
		if strings.TrimSpace(c.Hostname) == "" {
			return fmt.Errorf("gpu %s is missing Hostname", id)
		}
	}
	return nil
}

type nodeIndex struct {
	nodes []Node
	byKey map[string]Node
}

func indexNodes(nodes []Node) (nodeIndex, error) {
	cleaned := make([]Node, 0, len(nodes))
	byKey := map[string]Node{}
	for _, n := range nodes {
		n.Name = strings.TrimSpace(n.Name)
		n.Hostname = strings.TrimSpace(n.Hostname)
		if n.Name == "" {
			return nodeIndex{}, fmt.Errorf("node is missing a name")
		}
		key := strings.ToLower(n.Name)
		if _, ok := byKey[key]; ok {
			return nodeIndex{}, fmt.Errorf("node %q is listed twice", n.Name)
		}
		byKey[key] = n
		cleaned = append(cleaned, n)
	}
	return nodeIndex{nodes: cleaned, byKey: byKey}, nil
}

func demandByNode(pods []Pod, idx nodeIndex) (map[string]int, error) {
	out := map[string]int{}
	for _, p := range pods {
		if p.GPUs == 0 {
			continue
		}
		if p.GPUs < 0 {
			return nil, fmt.Errorf("pod %s requests a negative gpu count", p.Name)
		}
		nodeName := strings.TrimSpace(p.NodeName)
		if nodeName == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(p.Phase)) {
		case "running", "pending":
		case "succeeded", "failed":
			continue
		default:
			return nil, fmt.Errorf("pod %s has phase %q", p.Name, p.Phase)
		}
		node, ok := idx.byKey[strings.ToLower(nodeName)]
		if !ok {
			// Bound to a node this list does not contain. The cards on that
			// host are reported unhealthy because they also fail to match, so
			// the demand cannot mark some other node's cards allocated.
			continue
		}
		out[node.Name] += p.GPUs
	}
	return out, nil
}

func resolve(hostname string, idx nodeIndex) (Node, bool, error) {
	h := strings.TrimSpace(hostname)
	if h == "" {
		return Node{}, false, nil
	}
	var exact []Node
	for _, n := range idx.nodes {
		if strings.EqualFold(n.Name, h) || (n.Hostname != "" && strings.EqualFold(n.Hostname, h)) {
			exact = append(exact, n)
		}
	}
	exact = uniqueNodes(exact)
	if len(exact) == 1 {
		return exact[0], true, nil
	}
	if len(exact) > 1 {
		return Node{}, false, fmt.Errorf("hostname %q matches more than one node", hostname)
	}

	short := strings.ToLower(h)
	if i := strings.IndexByte(short, '.'); i >= 0 {
		short = short[:i]
	}
	var fuzzy []Node
	for _, n := range idx.nodes {
		if dnsLabel(n.Name) == short || (n.Hostname != "" && dnsLabel(n.Hostname) == short) {
			fuzzy = append(fuzzy, n)
		}
	}
	fuzzy = uniqueNodes(fuzzy)
	if len(fuzzy) == 1 {
		return fuzzy[0], true, nil
	}
	if len(fuzzy) > 1 {
		return Node{}, false, fmt.Errorf("hostname %q matches more than one node", hostname)
	}
	return Node{}, false, nil
}

func dnsLabel(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if i := strings.IndexByte(name, '.'); i >= 0 {
		return name[:i]
	}
	return name
}

func uniqueNodes(in []Node) []Node {
	if len(in) < 2 {
		return in
	}
	seen := map[string]bool{}
	out := make([]Node, 0, len(in))
	for _, n := range in {
		k := strings.ToLower(n.Name)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
	}
	return out
}
