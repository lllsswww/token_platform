package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/inventory"
)

var reportNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

func storageSKU(spec string) SKU {
	return SKU{SKUCode: "sto-100", ResourceType: TypeStorage, SpecJSON: json.RawMessage(spec)}
}

// summaryOf builds the summary the way the DB would, from a snapshot with no holds.
func summaryOf(storage []inventory.StorageTarget, network []inventory.NetworkTarget, holds []inventory.Hold) inventory.Summary {
	return inventory.BuildSummary(inventory.Snapshot{Storage: storage, Network: network}, holds, reportNow, time.Minute, 10)
}

func target(id int64, cluster string, free int, at time.Time) inventory.StorageTarget {
	return inventory.StorageTarget{
		ID: id, ClusterRef: cluster, StorageClass: "vast", Protocol: "nfs",
		CapacityTotalGB: 1000, CapacityFreeGB: free, Reachable: true, ObservedAt: at,
	}
}

func TestReportedInventorySumsPerTargetNotTotal(t *testing.T) {
	// Two targets with 150 GB free each and a 100 GB unit. 10% of each free is
	// kept back, so each sells 135 GB = 1 unit. Adding the targets first would
	// say 300/100 = 3; one slice can only come from one target, so it is 2.
	sum := summaryOf([]inventory.StorageTarget{
		target(1, "c1", 150, reportNow),
		target(2, "c2", 150, reportNow),
	}, nil, nil)
	view := ReportedInventory(storageSKU(`{"capacity_gb":100}`), sum)
	if view == nil || view.State != "" || view.Available != 2 {
		t.Fatalf("available %+v, want 2", view)
	}
	if view.Source != SourceReport || len(view.Targets) != 2 {
		t.Fatalf("view %+v", view)
	}
	for _, tg := range view.Targets {
		if tg.SellableUnits != 1 || tg.Sellable != 135 {
			t.Fatalf("target %+v", tg)
		}
	}
}

func TestReportedInventorySubtractsHoldsAndRespectsFilters(t *testing.T) {
	sum := summaryOf([]inventory.StorageTarget{
		target(1, "c1", 1000, reportNow),
		target(2, "c2", 1000, reportNow),
	}, nil, []inventory.Hold{{Holder: "st-1", Kind: inventory.KindStorage, TargetID: 1, Amount: 400}})
	// observed: c1 = 1000-400-100 = 500 -> 5 units; c2 = 900 -> 9 units
	if got := ReportedInventory(storageSKU(`{"capacity_gb":100}`), sum).Available; got != 14 {
		t.Fatalf("all clusters %d want 14", got)
	}
	if got := ReportedInventory(storageSKU(`{"capacity_gb":100,"cluster_ref":"c1"}`), sum).Available; got != 5 {
		t.Fatalf("c1 only %d want 5", got)
	}
	if got := ReportedInventory(storageSKU(`{"capacity_gb":100,"cluster_ref":"C1"}`), sum); got.State != StateUnreported {
		t.Fatalf("cluster names are case sensitive like the allocator: %+v", got)
	}
}

func TestReportedInventoryStatesAreNotSoldOut(t *testing.T) {
	spec := `{"capacity_gb":100,"storage_class":"vast"}`
	fresh := target(1, "c1", 1000, reportNow)
	old := target(1, "c1", 1000, reportNow.Add(-10*time.Minute))
	down := fresh
	down.Reachable = false

	cases := []struct {
		name    string
		targets []inventory.StorageTarget
		state   string
		avail   int
	}{
		{"live", []inventory.StorageTarget{fresh}, "", 9},
		{"sold out is live with zero", []inventory.StorageTarget{func() inventory.StorageTarget { x := fresh; x.CapacityFreeGB = 100; return x }()}, "", 0},
		{"nothing reported", nil, StateUnreported, 0},
		{"no matching class", []inventory.StorageTarget{func() inventory.StorageTarget { x := fresh; x.StorageClass = "ceph"; return x }()}, StateUnreported, 0},
		{"stale", []inventory.StorageTarget{old}, StateStale, 0},
		{"unreachable", []inventory.StorageTarget{down}, StateUnavailable, 0},
		{"stale and fresh: the fresh one counts", []inventory.StorageTarget{old, func() inventory.StorageTarget { x := fresh; x.ID = 2; x.Protocol = "smb"; return x }()}, "", 9},
	}
	for _, c := range cases {
		view := ReportedInventory(storageSKU(spec), summaryOf(c.targets, nil, nil))
		if view.State != c.state || view.Available != c.avail {
			t.Errorf("%s: state %q available %d, want %q %d", c.name, view.State, view.Available, c.state, c.avail)
		}
	}
}

func TestReportedInventoryQuotaSellsTheQuota(t *testing.T) {
	q := target(1, "c1", 400, reportNow) // customers wrote 600 GB
	q.Accounting = inventory.AccountingQuota
	sum := summaryOf([]inventory.StorageTarget{q}, nil, []inventory.Hold{{Holder: "st-1", Kind: inventory.KindStorage, TargetID: 1, Amount: 200}})
	// quota 900 - 200 held = 700 -> 7 units, whatever the 400 GB free says
	view := ReportedInventory(storageSKU(`{"capacity_gb":100}`), sum)
	if view.Available != 7 || view.Targets[0].Accounting != inventory.AccountingQuota {
		t.Fatalf("quota view %+v", view)
	}
}

func TestReportedInventoryNetwork(t *testing.T) {
	nets := []inventory.NetworkTarget{
		{ID: 1, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true, ObservedAt: reportNow},
		{ID: 2, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk2", BandwidthMbps: 10000, Healthy: false, ObservedAt: reportNow},
	}
	sku := SKU{SKUCode: "net-1g", ResourceType: TypeNetwork, SpecJSON: json.RawMessage(`{"bandwidth_mbps":1000,"fabric":"ib"}`)}
	view := ReportedInventory(sku, summaryOf(nil, nets, nil))
	// 10000 - 10% = 9000 -> 9 units; the unhealthy fabric sells nothing
	if view.Available != 9 || view.State != "" {
		t.Fatalf("network view %+v", view)
	}
	sku.SpecJSON = json.RawMessage(`{"bandwidth_mbps":1000,"fabric":"roce"}`)
	if got := ReportedInventory(sku, summaryOf(nil, nets, nil)); got.State != StateUnreported {
		t.Fatalf("other fabric %+v", got)
	}
}

func TestReportedInventoryOnlyForStorageAndNetwork(t *testing.T) {
	if got := ReportedInventory(SKU{ResourceType: TypeCompute}, inventory.Summary{}); got != nil {
		t.Fatalf("gpu has its own counter: %+v", got)
	}
}

func TestStockBlockSeparatesUnknownFromSoldOut(t *testing.T) {
	sku := storageSKU(`{}`)
	if err := stockBlock(sku, &InventoryView{}); err != nil {
		t.Fatalf("live: %v", err)
	}
	if err := stockBlock(sku, nil); err != nil {
		t.Fatalf("nil: %v", err)
	}
	un := stockBlock(sku, &InventoryView{State: StateUnreported})
	st := stockBlock(sku, &InventoryView{State: StateStale})
	av := stockBlock(sku, &InventoryView{State: StateUnavailable})
	for name, err := range map[string]error{"unreported": un, "stale": st, "unavailable": av} {
		if !errors.Is(err, ErrInventory) {
			t.Errorf("%s must still be an ErrInventory for older callers: %v", name, err)
		}
	}
	if !errors.Is(un, ErrInventoryUnreported) || errors.Is(un, ErrInventoryStale) {
		t.Fatalf("unreported %v", un)
	}
	if !errors.Is(st, ErrInventoryStale) || errors.Is(st, ErrInventoryUnreported) {
		t.Fatalf("stale %v", st)
	}
	status, code, msg := MapError(un)
	if status != http.StatusBadRequest || code != httperr.CodeInventoryUnreported || strings.Contains(msg, "insufficient") || !strings.Contains(msg, "未上报") {
		t.Fatalf("unreported mapped to %d %s %q", status, code, msg)
	}
	_, code, msg = MapError(st)
	if code != httperr.CodeInventoryStale || !strings.Contains(msg, "已过期") {
		t.Fatalf("stale mapped to %s %q", code, msg)
	}
	// a real sell-out keeps its old code
	_, code, _ = MapError(ErrInventory)
	if code != httperr.CodeInsufficientInventory {
		t.Fatalf("sell-out code %s", code)
	}
}

func TestBindOnSaleSpecReportNeedsATargetNotStock(t *testing.T) {
	models := []string{"demo"}
	targets := BindTargets{
		Storage: []inventory.StorageTarget{{ClusterRef: "c1", StorageClass: "vast", Protocol: "nfs", Fabric: "ib", NetworkID: "pk1"}},
		Network: []inventory.NetworkTarget{{ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1"}},
	}
	// no stock at all is fine in report mode...
	out, err := BindOnSaleSpecReport(TypeStorage, json.RawMessage(`{"capacity_gb":100}`), models, nil, targets)
	if err != nil {
		t.Fatalf("report storage without stock: %v", err)
	}
	if ParseSpec(out).Stock != nil {
		t.Fatalf("report mode must not invent a stock: %s", out)
	}
	// ...and the same spec is still refused by the legacy rule
	if _, err := BindOnSaleSpec(TypeStorage, json.RawMessage(`{"capacity_gb":100}`), models, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("legacy must still require stock: %v", err)
	}
	// an existing stock key is left alone (it is the legacy counter, kept for rollback)
	out, err = BindOnSaleSpecReport(TypeStorage, json.RawMessage(`{"capacity_gb":100,"stock":7}`), models, nil, targets)
	if err != nil || ParseSpec(out).Stock == nil || *ParseSpec(out).Stock != 7 {
		t.Fatalf("legacy counter must survive: %s %v", out, err)
	}
	// the size is still required
	if _, err := BindOnSaleSpecReport(TypeStorage, json.RawMessage(`{}`), models, nil, targets); !errors.Is(err, ErrInvalid) {
		t.Fatalf("capacity: %v", err)
	}
	// no matching target
	for _, spec := range []string{
		`{"capacity_gb":100,"storage_class":"ceph"}`,
		`{"capacity_gb":100,"cluster_ref":"c9"}`,
		`{"capacity_gb":100,"network_id":"pk9"}`,
	} {
		_, err := BindOnSaleSpecReport(TypeStorage, json.RawMessage(spec), models, nil, targets)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "没有匹配的存储目标") {
			t.Errorf("spec %s: %v", spec, err)
		}
	}
	if _, err := BindOnSaleSpecReport(TypeStorage, json.RawMessage(`{"capacity_gb":100}`), models, nil, BindTargets{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty book: %v", err)
	}
	// network
	if _, err := BindOnSaleSpecReport(TypeNetwork, json.RawMessage(`{"bandwidth_mbps":1000,"fabric":"ib"}`), models, nil, targets); err != nil {
		t.Fatalf("network: %v", err)
	}
	if _, err := BindOnSaleSpecReport(TypeNetwork, json.RawMessage(`{"bandwidth_mbps":1000,"fabric":"roce"}`), models, nil, targets); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "没有匹配的网络目标") {
		t.Fatalf("network target: %v", err)
	}
	// token and GPU rules do not change in report mode
	if _, err := BindOnSaleSpecReport(TypeToken, json.RawMessage(`{}`), models, nil, targets); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token: %v", err)
	}
}

func TestServiceReportModeSwitchAndStockRouting(t *testing.T) {
	book := &inventory.Memory{MaxAge: time.Hour}
	s := &Service{}
	for _, rt := range []string{TypeStorage, TypeNetwork, TypeToken} {
		if !s.usesLegacyStock(SKU{ResourceType: rt}) {
			t.Errorf("legacy mode: %s must use spec.stock", rt)
		}
	}
	if s.usesLegacyStock(SKU{ResourceType: TypeCompute}) {
		t.Error("gpu never had a stock counter")
	}
	// source=report without a book must not silently switch
	s.InventorySource = SourceReport
	if s.reportMode() || !s.usesLegacyStock(SKU{ResourceType: TypeStorage}) {
		t.Fatal("report mode needs an inventory reader")
	}
	s.Inventory = book
	if !s.reportMode() || !s.ReportMode() {
		t.Fatal("report mode should be on")
	}
	if s.usesLegacyStock(SKU{ResourceType: TypeStorage}) || s.usesLegacyStock(SKU{ResourceType: TypeNetwork}) {
		t.Fatal("report mode: storage and network use the report")
	}
	if !s.usesLegacyStock(SKU{ResourceType: TypeToken}) {
		t.Fatal("report mode leaves tokens alone")
	}
	s.InventorySource = SourceLegacy
	if s.reportMode() {
		t.Fatal("legacy source must win")
	}
}

func TestReserveAndReleaseStockAreNoopsInReportMode(t *testing.T) {
	// A nil store makes adjustSKUStock a no-op too, so prove the routing by
	// the decision function the two methods share.
	s := &Service{InventorySource: SourceReport, Inventory: &inventory.Memory{}}
	sku := SKU{ID: 5, ResourceType: TypeStorage}
	held := []heldStock{{sku: sku}, {sku: SKU{ID: 6, ResourceType: TypeToken}}, {sku: SKU{ID: 7, ResourceType: TypeCompute}}}
	got := s.legacyHeld(held)
	if len(got) != 1 || got[0].sku.ID != 6 {
		t.Fatalf("report mode keeps only token holds: %+v", got)
	}
	s.InventorySource = SourceLegacy
	if got := s.legacyHeld(held); len(got) != 2 {
		t.Fatalf("legacy keeps storage and token: %+v", got)
	}
}

func TestReportedInventoryReadFailureIsNotSoldOut(t *testing.T) {
	s := &Service{InventorySource: SourceReport, Inventory: failingReader{}}
	view := s.inventoryOf(context.Background(), storageSKU(`{"capacity_gb":100}`))
	if view == nil || view.State != StateUnavailable || view.Available != 0 {
		t.Fatalf("read failure %+v", view)
	}
}

type failingReader struct{}

func (failingReader) Summary(context.Context) (inventory.Summary, error) {
	return inventory.Summary{}, errors.New("mysql down")
}
func (failingReader) Snapshot(context.Context) (inventory.Snapshot, error) {
	return inventory.Snapshot{}, errors.New("mysql down")
}

func TestSummaryIsReadOncePerContext(t *testing.T) {
	r := &countingReader{}
	s := &Service{InventorySource: SourceReport, Inventory: r}
	ctx := withSummaryCache(context.Background())
	for i := 0; i < 5; i++ {
		_ = s.inventoryOf(ctx, storageSKU(`{"capacity_gb":100}`))
	}
	if r.n != 1 {
		t.Fatalf("summary read %d times for one list", r.n)
	}
	_ = s.inventoryOf(context.Background(), storageSKU(`{"capacity_gb":100}`))
	if r.n != 2 {
		t.Fatalf("a bare context reads fresh: %d", r.n)
	}
}

type countingReader struct{ n int }

func (c *countingReader) Summary(context.Context) (inventory.Summary, error) {
	c.n++
	return inventory.Summary{}, nil
}
func (c *countingReader) Snapshot(context.Context) (inventory.Snapshot, error) {
	return inventory.Snapshot{}, nil
}

func TestCarryStockKeepsTheLegacyCounter(t *testing.T) {
	cur := json.RawMessage(`{"capacity_gb":100,"stock":7,"note":"x"}`)
	out := carryStock(json.RawMessage(`{"capacity_gb":200}`), cur, TypeStorage)
	spec := ParseSpec(out)
	if spec.CapacityGB != 200 || spec.Stock == nil || *spec.Stock != 7 {
		t.Fatalf("carried %s", out)
	}
	// the caller's own stock wins
	out = carryStock(json.RawMessage(`{"capacity_gb":200,"stock":3}`), cur, TypeStorage)
	if s := ParseSpec(out); s.Stock == nil || *s.Stock != 3 {
		t.Fatalf("explicit stock %s", out)
	}
	// nothing to carry
	in := json.RawMessage(`{"capacity_gb":200}`)
	if got := carryStock(in, json.RawMessage(`{"capacity_gb":100}`), TypeStorage); string(got) != string(in) {
		t.Fatalf("no stock on the row: %s", got)
	}
	// other types are untouched
	if got := carryStock(in, cur, TypeCompute); string(got) != string(in) {
		t.Fatalf("compute: %s", got)
	}
	// empty incoming spec still gets the counter
	if s := ParseSpec(carryStock(nil, cur, TypeNetwork)); s.Stock == nil || *s.Stock != 7 {
		t.Fatal("empty incoming spec")
	}
	// garbage is passed through
	bad := json.RawMessage(`not json`)
	if got := carryStock(bad, cur, TypeStorage); string(got) != string(bad) {
		t.Fatalf("garbage: %s", got)
	}
}

func TestBriefTargetsListSellable(t *testing.T) {
	q := target(1, "c1", 500, reportNow)
	q.Accounting = inventory.AccountingQuota
	q.OvercommitRatio = 1.5
	storage, network := briefTargets(summaryOf([]inventory.StorageTarget{q}, []inventory.NetworkTarget{{ID: 2, ClusterRef: "c1", Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 1000, Healthy: true, ObservedAt: reportNow}}, nil))
	if len(storage) != 1 || storage[0].Sellable != 1350 || storage[0].Accounting != "quota" || storage[0].Overcommit != 1.5 || storage[0].State != "ok" {
		t.Fatalf("storage brief %+v", storage)
	}
	if len(network) != 1 || network[0].Sellable != 900 || network[0].Accounting != "observed" {
		t.Fatalf("network brief %+v", network)
	}
}
