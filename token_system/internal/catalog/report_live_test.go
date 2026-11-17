//go:build live

package catalog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/inventory"
	"token_system/internal/store"
	"token_system/internal/testdb"

	"github.com/shopspring/decimal"
)

// Needs a MySQL server. The database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13340)/catalog_live?parseTime=true&multiStatements=true'
//	go test -tags live ./internal/catalog -run LiveReport -v

type liveClock struct{ t time.Time }

func (c *liveClock) Now() time.Time { return c.t }

// Walks the whole of INVENTORY_SOURCE=report against the real tables:
// shelf stock, order precheck, provisioning, release, rollback, stale and
// unreported books, and the legacy path next to it.
func TestLiveReportModeProvisioning(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	clock := &liveClock{t: time.Now()}
	book := &inventory.DB{SQL: st.DB, Now: clock.Now}
	svc := NewService(NewStore(st.DB))
	svc.Now = clock.Now
	svc.Storage = ObservedStorage{Book: book}
	svc.Network = ObservedNetwork{Book: book}
	svc.Inventory = book
	svc.InventorySource = SourceReport

	publish := func(code string) {
		t.Helper()
		if _, err := st.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', 0, 0, 10, 1, 'published', ?)`, code, code, clock.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	report := func(free int, accounting string) {
		t.Helper()
		if err := book.Apply(ctx, inventory.Report{
			ClusterRef: "c1", ObservedAt: clock.Now(),
			Storage: []inventory.StorageTarget{{
				StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 1000, CapacityFreeGB: free,
				Reachable: true, Accounting: accounting,
			}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	report(1000, inventory.AccountingQuota)
	// A GPU pool in the same cluster: since 1G an order has to be placed in one
	// cluster that holds all of its resources, so the GPU step below must reach
	// the compute allocator (which is not wired in) rather than be refused up front.
	if _, err := st.DB.Exec(`INSERT INTO compute_pool (name, cluster_ref, gpu_type, capacity, status)
		VALUES ('pool-c1', 'c1', 'H100', 8, 'active')`); err != nil {
		t.Fatal(err)
	}

	mk := func(code, typ, spec string) SKU {
		t.Helper()
		sku, err := svc.CreateSKU(ctx, SKUWrite{
			SKUCode: code, Name: code, ResourceType: typ, BillingMode: BillSubscription,
			Status: StatusOffSale, Spec: []byte(spec),
		})
		if err != nil {
			t.Fatal(err)
		}
		publish(code)
		if _, err := st.DB.Exec(`UPDATE resource_sku SET status = 'on_sale' WHERE id = ?`, sku.ID); err != nil {
			t.Fatal(err)
		}
		return sku
	}
	disk := mk("sto-live", TypeStorage, `{"capacity_gb":100,"stock":5,"storage_class":"vast"}`)
	ceph := mk("sto-ceph", TypeStorage, `{"capacity_gb":100,"stock":5,"storage_class":"ceph"}`)
	gpu := mk("gpu-live", TypeCompute, `{"gpu_count":1}`)

	view := func(id int64) *InventoryView {
		t.Helper()
		got, err := svc.GetSKU(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return got.Inventory
	}
	holds := func() (n, amount int) {
		t.Helper()
		if err := st.DB.QueryRow(`SELECT COUNT(*), IFNULL(SUM(amount), 0) FROM inventory_hold`).Scan(&n, &amount); err != nil {
			t.Fatal(err)
		}
		return
	}
	stockInSpec := func(id int64) int {
		t.Helper()
		var n int
		if err := st.DB.QueryRow(`SELECT CAST(JSON_EXTRACT(spec_json, '$.stock') AS SIGNED) FROM resource_sku WHERE id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	order := func(no string, codes ...string) error {
		items := make([]PlanItem, 0, len(codes))
		for _, c := range codes {
			items = append(items, PlanItem{SKUCode: c, Quantity: decimal.NewFromInt(1)})
		}
		return svc.RunProvisioning(ctx, PaidOrder{OrderNo: no, TenantID: 1, Items: items})
	}

	// 1. shelf: quota 1000*0.9 = 900 GB -> 9 units of 100 GB, with the target listed
	v := view(disk.ID)
	if v.Source != SourceReport || v.State != "" || v.Available != 9 || len(v.Targets) != 1 {
		t.Fatalf("shelf view %+v", v)
	}
	if v.Targets[0].Accounting != inventory.AccountingQuota || v.Targets[0].SellableUnits != 9 {
		t.Fatalf("target %+v", v.Targets[0])
	}
	if got := view(ceph.ID); got.State != StateUnreported || got.Available != 0 {
		t.Fatalf("no ceph target: %+v", got)
	}
	targets, err := svc.SaleTargets(ctx)
	if err != nil || targets.InventorySource != SourceReport || len(targets.Storage) != 1 || targets.Storage[0].Sellable != 900 {
		t.Fatalf("sale targets %+v %v", targets, err)
	}

	// 2. precheck passes for a live SKU and names the reason for an unknown one
	if _, err := svc.PreviewPlan(ctx, []string{"sto-live"}, 0, false); err != nil {
		t.Fatalf("precheck: %v", err)
	}
	if _, err := svc.PreviewPlan(ctx, []string{"sto-ceph"}, 0, false); !errors.Is(err, ErrInventoryUnreported) {
		t.Fatalf("unreported precheck: %v", err)
	}

	// 3. provisioning holds in inventory_hold, never in spec.stock
	if err := order("O-LIVE-1", "sto-live"); err != nil {
		t.Fatalf("provision: %v", err)
	}
	if n, amount := holds(); n != 1 || amount != 100 {
		t.Fatalf("holds after provisioning: %d rows, %d GB", n, amount)
	}
	if got := view(disk.ID).Available; got != 8 {
		t.Fatalf("after one slice %d want 8", got)
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("report mode must not touch spec.stock: %d", got)
	}

	// 4. the customer writes 300 GB into the slice: a later report lowers free,
	// and quota accounting must not subtract it a second time
	report(700, "")
	if got := view(disk.ID).Available; got != 8 {
		t.Fatalf("after physical writes %d want 8", got)
	}
	var mode string
	if err := st.DB.QueryRow(`SELECT accounting FROM cluster_storage WHERE cluster_ref = 'c1'`).Scan(&mode); err != nil || mode != inventory.AccountingQuota {
		t.Fatalf("a report without accounting must keep quota: %q %v", mode, err)
	}

	// 5. release gives the slice back
	job, err := svc.Store.GetJobByOrder(ctx, "O-LIVE-1")
	if err != nil || job.Status != JobActive {
		t.Fatalf("job %+v %v", job, err)
	}
	insts, err := svc.Store.ListInstancesByProvisioning(ctx, job.ProvisioningID)
	if err != nil || len(insts) != 1 {
		t.Fatalf("instances %v %v", insts, err)
	}
	if _, err := svc.ReleaseInstance(ctx, insts[0].InstanceID); err != nil {
		t.Fatalf("release: %v", err)
	}
	if n, _ := holds(); n != 0 {
		t.Fatalf("holds after release: %d", n)
	}
	if got := view(disk.ID).Available; got != 9 {
		t.Fatalf("after release %d want 9", got)
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("release must not touch spec.stock: %d", got)
	}

	// 6. a failed order rolls back to zero holds: the storage slice is taken
	// first, then the GPU step fails (no compute allocator wired in)
	if err := order("O-LIVE-2", "sto-live", "gpu-live"); err == nil {
		t.Fatal("expected the GPU step to fail")
	}
	job, err = svc.Store.GetJobByOrder(ctx, "O-LIVE-2")
	if err != nil || job.Status != JobRolledBack {
		t.Fatalf("failed job %+v %v", job, err)
	}
	if n, _ := holds(); n != 0 {
		t.Fatalf("holds after rollback: %d", n)
	}
	if got := view(disk.ID).Available; got != 9 {
		t.Fatalf("after rollback %d want 9", got)
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("rollback must not touch spec.stock: %d", got)
	}
	_ = gpu

	// 7. a stale report is "unknown", not "sold out", and the precheck says so
	clock.t = clock.t.Add(5 * time.Minute)
	v = view(disk.ID)
	if v.State != StateStale || v.Available != 0 {
		t.Fatalf("stale view %+v", v)
	}
	_, err = svc.PreviewPlan(ctx, []string{"sto-live"}, 0, false)
	if !errors.Is(err, ErrInventoryStale) {
		t.Fatalf("stale precheck: %v", err)
	}
	status, code, msg := MapError(err)
	if status != 400 || code != httperr.CodeInventoryStale || !strings.Contains(msg, "已过期") {
		t.Fatalf("stale error maps to %d %s %q", status, code, msg)
	}
	if err := order("O-LIVE-3", "sto-live"); err == nil || !errors.Is(err, ErrInventory) {
		t.Fatalf("provisioning against a stale book must be refused as inventory: %v", err)
	}
	if n, _ := holds(); n != 0 {
		t.Fatalf("a refused order leaves no hold: %d", n)
	}
	report(700, "") // the collector is back
	if v = view(disk.ID); v.State != "" || v.Available != 9 {
		t.Fatalf("recovered view %+v", v)
	}

	// 8. listing on sale needs a matching target, not a stock number
	if _, err := svc.CreateSKU(ctx, SKUWrite{
		SKUCode: "sto-nomatch", Name: "x", ResourceType: TypeStorage, BillingMode: BillSubscription,
		Status: StatusOnSale, Spec: []byte(`{"capacity_gb":100,"storage_class":"nvme-none"}`),
	}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "没有匹配的存储目标") {
		t.Fatalf("on sale without a target: %v", err)
	}
	publish("sto-nostock")
	if _, err := svc.CreateSKU(ctx, SKUWrite{
		SKUCode: "sto-nostock", Name: "x", ResourceType: TypeStorage, BillingMode: BillSubscription,
		Status: StatusOnSale, Spec: []byte(`{"capacity_gb":100,"storage_class":"vast"}`),
	}); err != nil {
		t.Fatalf("on sale with a target and no stock field: %v", err)
	}
	// editing the SKU in report mode keeps the legacy counter for a rollback
	if _, err := svc.UpdateSKU(ctx, disk.ID, SKUWrite{
		SKUCode: "sto-live", Name: "renamed", ResourceType: TypeStorage, BillingMode: BillSubscription,
		Status: StatusOnSale, Spec: []byte(`{"capacity_gb":100,"storage_class":"vast"}`),
	}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("a report-mode edit must keep the legacy counter: %d", got)
	}

	// 9. back to legacy on the same data: spec.stock counts again, behaviour as before 1C
	svc.InventorySource = SourceLegacy
	v = view(disk.ID)
	if v.Source != "" || v.Kind != "stock" || v.Available != 5 || v.State != "" {
		t.Fatalf("legacy view %+v", v)
	}
	if err := order("O-LIVE-4", "sto-live"); err != nil {
		t.Fatalf("legacy provision: %v", err)
	}
	if got := stockInSpec(disk.ID); got != 4 {
		t.Fatalf("legacy provisioning must count spec.stock down: %d", got)
	}
	job, _ = svc.Store.GetJobByOrder(ctx, "O-LIVE-4")
	insts, _ = svc.Store.ListInstancesByProvisioning(ctx, job.ProvisioningID)
	if _, err := svc.ReleaseInstance(ctx, insts[0].InstanceID); err != nil {
		t.Fatal(err)
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("legacy release must give the unit back: %d", got)
	}
	if err := order("O-LIVE-5", "sto-live", "gpu-live"); err == nil {
		t.Fatal("expected the GPU step to fail")
	}
	if got := stockInSpec(disk.ID); got != 5 {
		t.Fatalf("legacy rollback must restore spec.stock: %d", got)
	}
	if n, _ := holds(); n != 0 {
		t.Fatalf("holds after the legacy runs: %d", n)
	}
	targets, err = svc.SaleTargets(ctx)
	if err != nil || targets.InventorySource != SourceLegacy || len(targets.Storage) != 0 {
		t.Fatalf("legacy sale targets %+v %v", targets, err)
	}
}

// Accounting survives a collector pass and an operator can flip it back.
func TestLiveReportAccountingPersistence(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	book := &inventory.DB{SQL: st.DB}
	row := func(accounting string, ratio float64) inventory.Report {
		return inventory.Report{ClusterRef: "c1", Storage: []inventory.StorageTarget{{
			StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 1000, CapacityFreeGB: 1000, Reachable: true,
			Accounting: accounting, OvercommitRatio: ratio,
		}}, Network: []inventory.NetworkTarget{{Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true, Accounting: accounting, OvercommitRatio: ratio}}}
	}
	read := func() (string, float64, string, float64) {
		t.Helper()
		snap, err := book.Snapshot(ctx)
		if err != nil || len(snap.Storage) != 1 || len(snap.Network) != 1 {
			t.Fatalf("snapshot %+v %v", snap, err)
		}
		return snap.Storage[0].Accounting, snap.Storage[0].OvercommitRatio, snap.Network[0].Accounting, snap.Network[0].OvercommitRatio
	}
	if err := book.Apply(ctx, row("", 0)); err != nil {
		t.Fatal(err)
	}
	if a, r, na, nr := read(); a != "observed" || r != 1 || na != "observed" || nr != 1 {
		t.Fatalf("defaults %s %v %s %v", a, r, na, nr)
	}
	if err := book.Apply(ctx, row("quota", 1.5)); err != nil {
		t.Fatal(err)
	}
	if a, r, na, nr := read(); a != "quota" || r != 1.5 || na != "quota" || nr != 1.5 {
		t.Fatalf("set %s %v %s %v", a, r, na, nr)
	}
	if err := book.Apply(ctx, row("", 0)); err != nil {
		t.Fatal(err)
	}
	if a, r, na, nr := read(); a != "quota" || r != 1.5 || na != "quota" || nr != 1.5 {
		t.Fatalf("a report that is silent about accounting changed it: %s %v %s %v", a, r, na, nr)
	}
	if err := book.Apply(ctx, row("observed", 0)); err != nil {
		t.Fatal(err)
	}
	if a, r, _, _ := read(); a != "observed" || r != 1.5 {
		t.Fatalf("flip back %s %v", a, r)
	}
	if err := book.Apply(ctx, row("bogus", 0)); !errors.Is(err, inventory.ErrBadAccounting) {
		t.Fatalf("bad mode: %v", err)
	}
	if err := book.Apply(ctx, row("quota", 99)); !errors.Is(err, inventory.ErrBadAccounting) {
		t.Fatalf("bad ratio: %v", err)
	}
	if a, r, _, _ := read(); a != "observed" || r != 1.5 {
		t.Fatalf("a refused report must not change anything: %s %v", a, r)
	}
}
