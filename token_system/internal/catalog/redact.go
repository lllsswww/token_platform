package catalog

import "token_system/internal/redact"

// Tenant views.
//
// Which cluster or node an order lands on is the platform's business (D12: the
// platform picks it, the customer never sees it). The DTOs below are what a
// tenant session may read: the same shapes with every cluster and node name
// removed, in fields, in specs and plans, and in the failure texts. The
// platform keeps the full DTOs; the HTTP layer picks by session.

// ForTenant is the job without cluster or node names.
func (d JobDTO) ForTenant() JobDTO {
	d.ClusterRef = ""
	d.RollbackReason = redact.PublicText(d.RollbackReason)
	d.Plan = redact.ScrubJSON(d.Plan)
	if d.Instances != nil {
		out := make([]InstanceDTO, len(d.Instances))
		for i, in := range d.Instances {
			out[i] = in.ForTenant()
		}
		d.Instances = out
	}
	if d.Steps != nil {
		out := make([]StepDTO, len(d.Steps))
		for i, st := range d.Steps {
			st.ErrorMessage = redact.PublicText(st.ErrorMessage)
			st.CompensateError = redact.PublicText(st.CompensateError)
			out[i] = st
		}
		d.Steps = out
	}
	return d
}

// ForTenant is the instance without cluster or node names.
func (d InstanceDTO) ForTenant() InstanceDTO {
	d.ClusterRef = ""
	d.Spec = redact.ScrubJSON(d.Spec)
	return d
}

// ForTenant is the SKU without cluster names in its spec, and with the stock
// reduced to what a buyer needs (how many, and whether the number is live):
// the per-target rows name clusters, nodes and storage endpoints.
func (d SKUDTO) ForTenant() SKUDTO {
	d.Spec = redact.ScrubJSON(d.Spec)
	if d.Inventory != nil {
		v := *d.Inventory
		v.Targets = nil
		d.Inventory = &v
	}
	return d
}

// ScrubPlanForTenant is the plan without cluster or node names in the item specs.
func ScrubPlanForTenant(items []PlanItem) []PlanItem {
	out := make([]PlanItem, len(items))
	for i, it := range items {
		it.SpecJSON = redact.ScrubJSON(it.SpecJSON)
		out[i] = it
	}
	return out
}

// ForTenant is the sale targets without the per-target storage and network
// rows, which name clusters. Models and pools stay: the order page uses them to
// tell whether a SKU is still bound to something that is switched on. Pool
// names are the platform's own labels and often carry the cluster, so only the
// ids are kept.
func (t SaleTargets) ForTenant() SaleTargets {
	t.Storage = nil
	t.Network = nil
	pools := make([]PoolTarget, len(t.Pools))
	for i, p := range t.Pools {
		p.Name = ""
		pools[i] = p
	}
	t.Pools = pools
	return t
}
