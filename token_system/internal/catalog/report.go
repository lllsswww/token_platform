package catalog

import (
	"context"
	"fmt"
	"strings"

	"token_system/internal/inventory"
)

// Where storage and network stock comes from (INVENTORY_SOURCE).
const (
	// SourceLegacy counts down resource_sku.spec_json "stock" on every order.
	// It is the default and the behaviour before batch 1C.
	SourceLegacy = "legacy"
	// SourceReport sells what the collectors reported (cluster_storage /
	// cluster_network) minus the holds, and never touches spec.stock.
	SourceReport = "report"
)

// Reported-inventory states. An empty state means "numbers are live"; a zero
// Available with an empty state is a real sell-out.
const (
	StateUnreported  = "unreported"  // no collector row matches this SKU
	StateStale       = "stale"       // matching rows exist but the last report is too old
	StateUnavailable = "unavailable" // fresh rows exist but none is usable (unreachable, unhealthy, detached) or the book could not be read
)

// Sentinel errors for a SKU that cannot be sold because its stock is unknown.
// Both wrap ErrInventory so every existing errors.Is(err, ErrInventory) check
// keeps working; MapError tells them apart from a real sell-out by code.
var (
	ErrInventoryUnreported = fmt.Errorf("%w: 库存尚未上报", ErrInventory)
	ErrInventoryStale      = fmt.Errorf("%w: 库存上报已过期", ErrInventory)
)

// InventoryReader is what report mode needs from the inventory book: the
// summary (sellable per target with holds applied) and the raw snapshot (to
// check a SKU has a target at all). *inventory.DB and *inventory.Memory
// implement it.
type InventoryReader interface {
	Summary(ctx context.Context) (inventory.Summary, error)
	Snapshot(ctx context.Context) (inventory.Snapshot, error)
}

// InventoryTargetView is one collector target that matches a SKU, with the
// number of whole SKU units it can still sell.
type InventoryTargetView struct {
	ClusterRef    string  `json:"cluster_ref"`
	Name          string  `json:"name"`
	Accounting    string  `json:"accounting"`
	Overcommit    float64 `json:"overcommit_ratio,omitempty"`
	State         string  `json:"state"`
	Sellable      int     `json:"sellable"`
	SellableUnits int     `json:"sellable_units"`
	AgeSec        int     `json:"age_sec"`
}

func (s *Service) reportMode() bool {
	return s != nil && s.InventorySource == SourceReport && s.Inventory != nil
}

// ReportMode tells callers (HTTP handlers) which stock source is in force.
func (s *Service) ReportMode() bool { return s.reportMode() }

// usesLegacyStock is true for SKUs whose stock is still counted in spec.stock:
// every non-GPU SKU in legacy mode, and nothing but tokens in report mode
// (GPU never had a counter; storage and network move to the report).
func (s *Service) usesLegacyStock(sku SKU) bool {
	switch sku.ResourceType {
	case TypeCompute:
		return false
	case TypeStorage, TypeNetwork:
		return !s.reportMode()
	default:
		return true
	}
}

type summaryCacheKey struct{}

type summaryCache struct {
	loaded bool
	sum    inventory.Summary
	err    error
}

// withSummaryCache lets every inventoryOf call made with the returned context
// share one read of the book (a catalog list has one call per SKU).
func withSummaryCache(ctx context.Context) context.Context {
	if ctx.Value(summaryCacheKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, summaryCacheKey{}, &summaryCache{})
}

func (s *Service) reportedSummary(ctx context.Context) (inventory.Summary, error) {
	if c, ok := ctx.Value(summaryCacheKey{}).(*summaryCache); ok {
		if !c.loaded {
			c.sum, c.err = s.Inventory.Summary(ctx)
			c.loaded = true
		}
		return c.sum, c.err
	}
	return s.Inventory.Summary(ctx)
}

// reportedInventoryOf is the report-mode inventoryOf for storage and network.
func (s *Service) reportedInventoryOf(ctx context.Context, sku SKU) *InventoryView {
	sum, err := s.reportedSummary(ctx)
	if err != nil {
		// A book we cannot read says nothing about stock: never show it as sold out.
		return &InventoryView{Kind: "report", Source: SourceReport, State: StateUnavailable}
	}
	return ReportedInventory(sku, sum)
}

// unitOf is the amount one SKU unit takes from a target: GB for storage, Mbps
// for network. A spec without a size counts as 1, matching what the providers
// reserve.
func unitOf(sku SKU) int {
	spec := ParseSpec(sku.SpecJSON)
	n := spec.CapacityGB
	if sku.ResourceType == TypeNetwork {
		n = spec.BandwidthMbps
	}
	if n <= 0 {
		return 1
	}
	return n
}

// ReportedInventory computes a storage or network SKU's stock from a summary
// of the book: per matching target floor(sellable / unit), summed.
//
// State separates "unknown" from "sold out": with no matching row the SKU is
// unreported; with matching rows that are all stale it is stale; with fresh
// rows that are all unusable it is unavailable. Only when at least one matching
// target is usable are the numbers live, and then Available == 0 is a sell-out.
func ReportedInventory(sku SKU, sum inventory.Summary) *InventoryView {
	view := &InventoryView{Kind: "report", Source: SourceReport, Targets: []InventoryTargetView{}}
	unit := unitOf(sku)
	spec := ParseSpec(sku.SpecJSON)
	matched, fresh, usable := 0, 0, 0

	switch sku.ResourceType {
	case TypeStorage:
		for _, t := range sum.Storage {
			if !inventory.MatchStorage(t.StorageTarget, spec.ClusterRef, spec.StorageClass, spec.Fabric, spec.NetworkID) {
				continue
			}
			matched++
			if t.Fresh {
				fresh++
			}
			units := 0
			if t.State == inventory.StateOK {
				usable++
				units = t.SellableGB / unit
			}
			view.Available += units
			view.Targets = append(view.Targets, InventoryTargetView{
				ClusterRef: t.ClusterRef,
				Name:       joinName(t.StorageClass, t.Protocol, t.NetworkID),
				Accounting: accountingOf(t.Accounting), Overcommit: ratioView(t.Accounting, t.OvercommitRatio),
				State: t.State, Sellable: t.SellableGB, SellableUnits: units, AgeSec: t.AgeSec,
			})
		}
	case TypeNetwork:
		for _, t := range sum.Network {
			if !inventory.MatchNetwork(t.NetworkTarget, spec.ClusterRef, spec.Fabric, spec.NetworkID) {
				continue
			}
			matched++
			if t.Fresh {
				fresh++
			}
			units := 0
			if t.State == inventory.StateOK {
				usable++
				units = t.SellableMbps / unit
			}
			view.Available += units
			view.Targets = append(view.Targets, InventoryTargetView{
				ClusterRef: t.ClusterRef,
				Name:       joinName(t.Fabric, t.NetworkID),
				Accounting: accountingOf(t.Accounting), Overcommit: ratioView(t.Accounting, t.OvercommitRatio),
				State: t.State, Sellable: t.SellableMbps, SellableUnits: units, AgeSec: t.AgeSec,
			})
		}
	default:
		return nil
	}
	view.Capacity = view.Available
	switch {
	case matched == 0:
		view.State = StateUnreported
	case fresh == 0:
		view.State = StateStale
	case usable == 0:
		view.State = StateUnavailable
	}
	if view.State != "" {
		view.Available = 0
	}
	return view
}

func accountingOf(mode string) string {
	if inventory.IsQuota(mode) {
		return inventory.AccountingQuota
	}
	return inventory.AccountingObserved
}

func ratioView(mode string, ratio float64) float64 {
	if !inventory.IsQuota(mode) {
		return 0
	}
	return inventory.RatioOf(ratio)
}

func joinName(parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "/")
}

// stockBlock turns a report-mode view that cannot sell into the error the
// order precheck returns. A live view (State == "") is handled by the caller's
// quantity check.
func stockBlock(sku SKU, view *InventoryView) error {
	if view == nil {
		return nil
	}
	switch view.State {
	case "":
		return nil
	case StateUnreported:
		return fmt.Errorf("%w（%s）", ErrInventoryUnreported, sku.SKUCode)
	case StateStale:
		return fmt.Errorf("%w（%s）", ErrInventoryStale, sku.SKUCode)
	default:
		return fmt.Errorf("%w: %s 当前没有可用的资源目标", ErrInventory, sku.SKUCode)
	}
}

// BindTargets is the slice of the book BindOnSaleSpecReport checks a SKU against.
type BindTargets struct {
	Storage []inventory.StorageTarget
	Network []inventory.NetworkTarget
}

// SaleTargetBrief is a collector target as the SKU editor lists it.
type SaleTargetBrief struct {
	ClusterRef string  `json:"cluster_ref"`
	Name       string  `json:"name"`
	Class      string  `json:"class,omitempty"`
	Fabric     string  `json:"fabric,omitempty"`
	NetworkID  string  `json:"network_id,omitempty"`
	Accounting string  `json:"accounting"`
	State      string  `json:"state"`
	Sellable   int     `json:"sellable"`
	Overcommit float64 `json:"overcommit_ratio,omitempty"`
}
