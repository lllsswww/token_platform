package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"token_system/internal/inventory"
	"token_system/internal/redact"

	"github.com/shopspring/decimal"
)

// Cluster-aware placement (batch 1G).
//
// Every resource of one order must live in one cluster: the storage has to be
// mountable from the GPU nodes and the network has to be the one they sit on.
// The platform chooses that cluster itself (decision D12): among the clusters
// that can still sell every resource of the order it takes the one with the
// most headroom, and records it on the provisioning job.
//
// The check is only active when there is something to check against: either
// storage/network stock comes from reports (INVENTORY_SOURCE=report) or GPUs
// are counted per node (GPU_ALLOCATION=node). With neither, an order is placed
// exactly as before 1G.

// ErrNoJointCluster means no single cluster can sell every resource of the
// order. It wraps ErrInventory, so existing errors.Is(err, ErrInventory)
// checks keep working; MapError tells it apart by code.
var ErrNoJointCluster = fmt.Errorf("%w: 没有可同时提供全部资源的集群", ErrInventory)

// Why a resource has no sellable unit in a cluster.
const (
	shortNone        = "none"        // nothing of this kind is reported for the cluster
	shortStale       = "stale"       // reported, but the last report is too old
	shortUnavailable = "unavailable" // fresh, but unreachable / unhealthy / detached / pool in maintenance
	shortFull        = "full"        // live, but nothing left to sell
	shortPinned      = "pinned"      // the SKU is pinned to another cluster
)

var shortText = map[string]string{
	shortNone:        "该集群没有这类资源",
	shortStale:       "上报已过期",
	shortUnavailable: "当前不可用",
	shortFull:        "已售完",
	shortPinned:      "商品固定在其他集群",
}

// poolFact is one active GPU pool as placement sees it.
type poolFact struct {
	ID       int64
	Name     string
	Cluster  string
	GPUType  string
	Capacity int
	Used     int
	Active   bool
}

// placementFacts is everything the cluster choice reads.
type placementFacts struct {
	// Report: storage and network are counted from reports, so they bind an
	// order to a cluster. Off, they are cluster-less (the legacy stock counters).
	Report bool
	// NodeGPU: GPUs covered by reports are counted per node.
	NodeGPU bool
	Sum     inventory.Summary
	Pools   []poolFact
}

// placementItem is one resource of an order, reduced to what placement needs.
type placementItem struct {
	SKUCode string
	Type    string
	Spec    Spec
	// Qty is the item quantity; a GPU SKU without a gpu_count uses it as the card count.
	Qty int
}

// itemFit is how many units of one resource a cluster can still sell.
type itemFit struct {
	SKUCode string
	Type    string
	Units   int
	Reason  string // empty when Units > 0
}

func (f itemFit) ok() bool { return f.Units >= 1 }

func sameCluster(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// poolFor is the pool the allocator would take for a GPU item inside a
// cluster: the pinned pool, else the first active pool of the GPU type, else
// the first active pool of the cluster (compute.Local.pickPoolIn).
func poolFor(spec Spec, cluster string, pools []poolFact) (poolFact, bool) {
	if spec.PoolID > 0 {
		for _, p := range pools {
			if p.ID == spec.PoolID {
				if p.Active && sameCluster(p.Cluster, cluster) {
					return p, true
				}
				return poolFact{}, false
			}
		}
		return poolFact{}, false
	}
	var fallback *poolFact
	for i := range pools {
		p := pools[i]
		if !p.Active || !sameCluster(p.Cluster, cluster) {
			continue
		}
		if spec.GPUType != "" && strings.EqualFold(strings.TrimSpace(p.GPUType), strings.TrimSpace(spec.GPUType)) {
			return p, true
		}
		if fallback == nil || p.ID < fallback.ID {
			fallback = &pools[i]
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return poolFact{}, false
}

func cardsOf(it placementItem) int {
	if it.Spec.GPUCount > 0 {
		return it.Spec.GPUCount
	}
	if it.Qty > 1 {
		return it.Qty
	}
	return 1
}

// fitOf counts the units of one item a cluster can still sell. constrained is
// false when the item does not bind the order to a cluster (tokens, and
// storage/network while their stock is not counted from reports).
func fitOf(it placementItem, cluster string, f placementFacts) (fit itemFit, constrained bool) {
	fit = itemFit{SKUCode: it.SKUCode, Type: it.Type}
	if pin := strings.TrimSpace(it.Spec.ClusterRef); pin != "" && !sameCluster(pin, cluster) {
		switch it.Type {
		case TypeCompute:
			fit.Reason = shortPinned
			return fit, true
		case TypeStorage, TypeNetwork:
			if f.Report {
				fit.Reason = shortPinned
				return fit, true
			}
		}
	}
	switch it.Type {
	case TypeCompute:
		return gpuFit(it, cluster, f), true
	case TypeStorage:
		if !f.Report {
			return fit, false
		}
		unit := it.Spec.CapacityGB
		if unit <= 0 {
			unit = 1
		}
		matched, fresh, usable := 0, 0, 0
		for _, t := range f.Sum.Storage {
			if !sameCluster(t.ClusterRef, cluster) || !inventory.MatchStorage(t.StorageTarget, "", it.Spec.StorageClass, it.Spec.Fabric, it.Spec.NetworkID) {
				continue
			}
			matched++
			if t.Fresh {
				fresh++
			}
			if t.State == inventory.StateOK {
				usable++
				fit.Units += t.SellableGB / unit
			}
		}
		fit.Reason = targetReason(fit.Units, matched, fresh, usable)
		return fit, true
	case TypeNetwork:
		if !f.Report {
			return fit, false
		}
		unit := it.Spec.BandwidthMbps
		if unit <= 0 {
			unit = 1
		}
		matched, fresh, usable := 0, 0, 0
		for _, t := range f.Sum.Network {
			if !sameCluster(t.ClusterRef, cluster) || !inventory.MatchNetwork(t.NetworkTarget, "", it.Spec.Fabric, it.Spec.NetworkID) {
				continue
			}
			matched++
			if t.Fresh {
				fresh++
			}
			if t.State == inventory.StateOK {
				usable++
				fit.Units += t.SellableMbps / unit
			}
		}
		fit.Reason = targetReason(fit.Units, matched, fresh, usable)
		return fit, true
	default:
		return fit, false
	}
}

func targetReason(units, matched, fresh, usable int) string {
	switch {
	case units > 0:
		return ""
	case matched == 0:
		return shortNone
	case fresh == 0:
		return shortStale
	case usable == 0:
		return shortUnavailable
	default:
		return shortFull
	}
}

func gpuFit(it placementItem, cluster string, f placementFacts) itemFit {
	fit := itemFit{SKUCode: it.SKUCode, Type: it.Type}
	pool, ok := poolFor(it.Spec, cluster, f.Pools)
	if !ok {
		fit.Reason = shortNone
		return fit
	}
	need := cardsOf(it)
	if f.NodeGPU {
		nodes := inventory.NodesOf(f.Sum.GPU.Groups, pool.Cluster, pool.GPUType)
		if nodes.Covered {
			fit.Units = nodes.Units(need)
			switch {
			case fit.Units > 0:
			case !nodes.Fresh:
				fit.Reason = shortStale
			default:
				fit.Reason = shortFull
			}
			return fit
		}
	}
	// No node-level data for this pool: its capacity minus what is running.
	if free := pool.Capacity - pool.Used; free >= need {
		fit.Units = free / need
	} else {
		fit.Reason = shortFull
	}
	return fit
}

// clusterNames lists every cluster something is reported or pooled for, in a
// stable order. The first spelling seen wins; reports come first because they
// are what the providers match against.
func clusterNames(f placementFacts) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ref string) {
		ref = strings.TrimSpace(ref)
		key := strings.ToLower(ref)
		if ref == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, ref)
	}
	for _, t := range f.Sum.Storage {
		add(t.ClusterRef)
	}
	for _, t := range f.Sum.Network {
		add(t.ClusterRef)
	}
	for _, g := range f.Sum.GPU.Groups {
		add(g.ClusterRef)
	}
	for _, p := range f.Pools {
		if p.Active {
			add(p.Cluster)
		}
	}
	sort.Strings(out)
	return out
}

// clusterVerdict is how one cluster fares for a whole order.
type clusterVerdict struct {
	Cluster  string
	Fits     []itemFit
	Headroom int // smallest Units over the constrained items
	Missing  []itemFit
}

// evaluateClusters scores every candidate cluster. Items that do not bind the
// order to a cluster are skipped; with no constrained item at all the verdicts
// are empty.
func evaluateClusters(items []placementItem, f placementFacts, candidates []string) []clusterVerdict {
	var out []clusterVerdict
	for _, c := range candidates {
		v := clusterVerdict{Cluster: c, Headroom: -1}
		for _, it := range items {
			fit, constrained := fitOf(it, c, f)
			if !constrained {
				continue
			}
			v.Fits = append(v.Fits, fit)
			if !fit.ok() {
				v.Missing = append(v.Missing, fit)
				continue
			}
			if v.Headroom < 0 || fit.Units < v.Headroom {
				v.Headroom = fit.Units
			}
		}
		if len(v.Fits) > 0 {
			out = append(out, v)
		}
	}
	return out
}

// chooseCluster picks the cluster an order is placed in. anchor is a cluster
// the order already names (a SKU pinned it); with no constrained item it is
// returned unchanged. The error is ErrNoJointCluster with the missing
// resources spelled out.
func chooseCluster(items []placementItem, f placementFacts, anchor string) (string, error) {
	anchor = strings.TrimSpace(anchor)
	candidates := clusterNames(f)
	if anchor != "" {
		candidates = []string{anchor}
	}
	verdicts := evaluateClusters(items, f, candidates)
	if len(verdicts) == 0 {
		if hasConstrained(items, f) && anchor == "" {
			return "", fmt.Errorf("%w：目前没有任何集群上报了可用的资源", ErrNoJointCluster)
		}
		return anchor, nil
	}
	var best *clusterVerdict
	for i := range verdicts {
		v := &verdicts[i]
		if len(v.Missing) > 0 {
			continue
		}
		if best == nil || v.Headroom > best.Headroom {
			best = v
		}
	}
	if best != nil {
		return best.Cluster, nil
	}
	return "", noJointError(verdicts)
}

// hasConstrained is true when some item of the order must be placed in a cluster.
func hasConstrained(items []placementItem, f placementFacts) bool {
	for _, it := range items {
		switch it.Type {
		case TypeCompute:
			return true
		case TypeStorage, TypeNetwork:
			if f.Report {
				return true
			}
		}
	}
	return false
}

// noJointError names, per cluster, what it lacks. A type no cluster can sell
// at all is called out first, because no amount of re-picking helps there.
func noJointError(verdicts []clusterVerdict) error {
	anywhere := map[string]bool{} // type -> some cluster can sell it
	types := map[string]bool{}
	for _, v := range verdicts {
		for _, fit := range v.Fits {
			types[fit.Type] = true
			if fit.ok() {
				anywhere[fit.Type] = true
			}
		}
	}
	var none []string
	for _, t := range []string{TypeCompute, TypeStorage, TypeNetwork} {
		if types[t] && !anywhere[t] {
			none = append(none, resourceTypeLabel(t))
		}
	}
	var parts []string
	short := map[string]bool{} // type -> some cluster lacks it
	for _, v := range verdicts {
		var lack []string
		for _, m := range v.Missing {
			short[m.Type] = true
			lack = append(lack, fmt.Sprintf("%s（%s，%s）", resourceTypeLabel(m.Type), m.SKUCode, shortText[m.Reason]))
		}
		parts = append(parts, fmt.Sprintf("集群 %s 缺 %s", v.Cluster, strings.Join(lack, "、")))
	}
	var involved []string
	for _, t := range []string{TypeCompute, TypeStorage, TypeNetwork} {
		if short[t] {
			involved = append(involved, resourceTypeLabel(t))
		}
	}
	head := fmt.Sprintf("没有一个集群能同时提供订单里的全部资源（涉及：%s）", strings.Join(involved, "、"))
	if len(none) > 0 {
		head = fmt.Sprintf("没有任何集群能提供%s", strings.Join(none, "、"))
	}
	// Everything before the mark is for every audience; the per-cluster detail
	// names infrastructure and is cut off for tenants (internal/redact).
	return fmt.Errorf("%w：%s。%s%s", ErrNoJointCluster, head, redact.DetailMark, strings.Join(parts, "；"))
}

// loadPoolFacts reads the GPU pools with the cards their running instances take.
func (s *Service) loadPoolFacts(ctx context.Context) ([]poolFact, error) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return nil, nil
	}
	rows, err := s.Store.DB.QueryContext(ctx, `
		SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, p.status,
		       IFNULL((SELECT SUM(i.gpu_count) FROM compute_instance i
		               WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')), 0)
		FROM compute_pool p
		ORDER BY p.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []poolFact
	for rows.Next() {
		var p poolFact
		var status string
		if err := rows.Scan(&p.ID, &p.Name, &p.Cluster, &p.GPUType, &p.Capacity, &status, &p.Used); err != nil {
			return nil, err
		}
		p.Active = status == "active"
		out = append(out, p)
	}
	return out, rows.Err()
}

// placementActive tells whether orders are placed by cluster at all.
func (s *Service) placementActive() bool {
	return s != nil && s.Inventory != nil && (s.reportMode() || s.NodeGPU)
}

func (s *Service) placementFacts(ctx context.Context) (placementFacts, error) {
	sum, err := s.reportedSummary(ctx)
	if err != nil {
		return placementFacts{}, err
	}
	pools, err := s.loadPoolFacts(ctx)
	if err != nil {
		return placementFacts{}, err
	}
	return placementFacts{Report: s.reportMode(), NodeGPU: s.NodeGPU, Sum: sum, Pools: pools}, nil
}

func placementItems(plan []PlanItem, byCode map[string]SKU) []placementItem {
	out := make([]placementItem, 0, len(plan))
	for _, it := range plan {
		spec := ParseSpec(it.SpecJSON)
		if len(it.SpecJSON) == 0 {
			if sku, ok := byCode[it.SKUCode]; ok {
				spec = ParseSpec(sku.SpecJSON)
			}
		}
		qty := 1
		if it.Quantity.GreaterThan(decimal.NewFromInt(1)) {
			qty = int(it.Quantity.IntPart())
		}
		out = append(out, placementItem{SKUCode: it.SKUCode, Type: it.ResourceType, Spec: spec, Qty: qty})
	}
	return out
}

// selectCluster is chooseCluster for a real order: it reads the facts. Reads
// that fail are reported as they are: an unreadable book says nothing about
// stock, so it must not turn into "no cluster can sell this".
func (s *Service) selectCluster(ctx context.Context, plan []PlanItem, byCode map[string]SKU, anchor string) (string, error) {
	if !s.placementActive() {
		return anchor, nil
	}
	f, err := s.placementFacts(ctx)
	if err != nil {
		return "", err
	}
	return chooseCluster(placementItems(plan, byCode), f, anchor)
}

// checkJointCluster is the order precheck: the same decision as provisioning
// would make, without touching anything.
func (s *Service) checkJointCluster(ctx context.Context, plan []PlanItem, byCode map[string]SKU) error {
	if !s.placementActive() {
		return nil
	}
	anchor, err := s.planCluster(ctx, plan)
	if err != nil {
		return err
	}
	_, err = s.selectCluster(ctx, plan, byCode, anchor)
	return err
}

// gpuNodeView is the node-level stock of a GPU SKU, or nil when node-level
// accounting does not apply to it (off, or no report covers its pool): the
// caller then shows the pool's capacity as before. Available counts whole
// instances: per node floor(sellable cards / cards per instance), summed over
// every cluster that has a pool for the SKU.
func (s *Service) gpuNodeView(ctx context.Context, sku SKU) *InventoryView {
	if s == nil || !s.NodeGPU || s.Inventory == nil {
		return nil
	}
	sum, err := s.reportedSummary(ctx)
	if err != nil {
		// An unreadable book is not a sell-out.
		return &InventoryView{Kind: "gpu", Source: SourceReport, State: StateUnavailable, Targets: []InventoryTargetView{}}
	}
	pools, err := s.loadPoolFacts(ctx)
	if err != nil {
		return &InventoryView{Kind: "gpu", Source: SourceReport, State: StateUnavailable, Targets: []InventoryTargetView{}}
	}
	spec := ParseSpec(sku.SpecJSON)
	it := placementItem{SKUCode: sku.SKUCode, Type: TypeCompute, Spec: spec, Qty: 1}
	f := placementFacts{NodeGPU: true, Sum: sum, Pools: pools}
	need := cardsOf(it)

	view := &InventoryView{Kind: "gpu", Source: SourceReport, Targets: []InventoryTargetView{}}
	covered, fresh := 0, 0
	seen := map[string]bool{}
	for _, c := range clusterNames(f) {
		pool, ok := poolFor(spec, c, pools)
		if !ok {
			continue
		}
		nodes := inventory.NodesOf(sum.GPU.Groups, pool.Cluster, pool.GPUType)
		if !nodes.Covered {
			// A pool without reports is still counted by its capacity.
			view.Available += gpuFit(it, c, f).Units
			continue
		}
		key := strings.ToLower(pool.Cluster) + "\x00" + strings.ToLower(pool.GPUType)
		if seen[key] {
			continue
		}
		seen[key] = true
		covered++
		if nodes.Fresh {
			fresh++
		}
		for _, g := range nodes.Nodes {
			units := g.Sellable / need
			state := inventory.StateOK
			if !g.Fresh {
				state = inventory.StateStale
			}
			view.Targets = append(view.Targets, InventoryTargetView{
				ClusterRef: g.ClusterRef, Name: g.NodeName, State: state,
				Sellable: g.Sellable, SellableUnits: units, AgeSec: g.AgeSec,
			})
		}
		fit := gpuFit(it, c, f)
		view.Available += fit.Units
	}
	if covered == 0 {
		return nil
	}
	view.Capacity = view.Available
	if fresh == 0 {
		view.State = StateStale
		view.Available = 0
	}
	return view
}

// verifyPlacement checks that a compute instance really landed in the cluster
// the order was placed in. An old compute service ignores cluster_ref, so the
// answer is checked instead of trusted.
func (s *Service) verifyPlacement(ctx context.Context, cluster string, poolID int64) error {
	cluster = strings.TrimSpace(cluster)
	if cluster == "" || poolID <= 0 || s == nil || s.Store == nil || s.Store.DB == nil {
		return nil
	}
	var got string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT cluster_ref FROM compute_pool WHERE id = ?`, poolID).Scan(&got)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // a pool that is not in the table cannot be checked
	}
	if err != nil {
		return err
	}
	if !sameCluster(got, cluster) {
		return fmt.Errorf("%w: 算力实例没有落在订单选定的集群内%s算力实例落在集群 %s，订单要求集群 %s", ErrInventory, redact.DetailMark, got, cluster)
	}
	return nil
}

// deliverableIn tells whether a cluster could ever deliver an item, ignoring
// how much is left and how old the report is: a bundle is built once and sold
// for a long time, so only the layout matters. constrained is false for items
// that do not bind the order to a cluster.
func deliverableIn(it placementItem, cluster string, f placementFacts) (ok bool, constrained bool) {
	pin := strings.TrimSpace(it.Spec.ClusterRef)
	switch it.Type {
	case TypeCompute:
		if pin != "" && !sameCluster(pin, cluster) {
			return false, true
		}
		_, found := poolFor(it.Spec, cluster, f.Pools)
		return found, true
	case TypeStorage:
		if !f.Report {
			return false, false
		}
		if pin != "" && !sameCluster(pin, cluster) {
			return false, true
		}
		for _, t := range f.Sum.Storage {
			if sameCluster(t.ClusterRef, cluster) && inventory.MatchStorage(t.StorageTarget, "", it.Spec.StorageClass, it.Spec.Fabric, it.Spec.NetworkID) {
				return true, true
			}
		}
		return false, true
	case TypeNetwork:
		if !f.Report {
			return false, false
		}
		if pin != "" && !sameCluster(pin, cluster) {
			return false, true
		}
		for _, t := range f.Sum.Network {
			if sameCluster(t.ClusterRef, cluster) && inventory.MatchNetwork(t.NetworkTarget, "", it.Spec.Fabric, it.Spec.NetworkID) {
				return true, true
			}
		}
		return false, true
	default:
		return false, false
	}
}

// checkDeliverable is the on-sale check of a bundle: some cluster has to be
// able to deliver every resource in it. Fewer than two constrained resources
// can never disagree with each other, so they pass.
func checkDeliverable(items []placementItem, f placementFacts) error {
	constrained := 0
	for _, it := range items {
		if _, c := deliverableIn(it, "", f); c {
			constrained++
		}
	}
	if constrained < 2 {
		return nil
	}
	candidates := clusterNames(f)
	var parts []string
	for _, c := range candidates {
		var lack []string
		for _, it := range items {
			ok, cons := deliverableIn(it, c, f)
			if cons && !ok {
				lack = append(lack, fmt.Sprintf("%s（%s）", resourceTypeLabel(it.Type), it.SKUCode))
			}
		}
		if len(lack) == 0 {
			return nil
		}
		parts = append(parts, fmt.Sprintf("集群 %s 缺 %s", c, strings.Join(lack, "、")))
	}
	if len(parts) == 0 {
		return fmt.Errorf("%w: 套餐里的资源没有任何集群能提供", ErrInvalid)
	}
	return fmt.Errorf("%w: 套餐里的资源没有同时能交付的集群。%s", ErrInvalid, strings.Join(parts, "；"))
}

// checkBundleCluster runs checkDeliverable for a bundle that goes on sale.
func (s *Service) checkBundleCluster(ctx context.Context, items []placementItem) error {
	if !s.placementActive() {
		return nil
	}
	f, err := s.placementFacts(ctx)
	if err != nil {
		return err
	}
	return checkDeliverable(items, f)
}
