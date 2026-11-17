//go:build live

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"token_system/internal/compute"
	"token_system/internal/httperr"
	"token_system/internal/inventory"
	"token_system/internal/store"
	"token_system/internal/testdb"

	"github.com/shopspring/decimal"
)

// Needs a MySQL server (see report_live_test.go for MYSQL_DSN):
//
//	go test -tags live ./internal/catalog -run LiveJointCluster -v

// localAlloc lets the in-process allocator stand in for the compute service.
type localAlloc struct{ L *compute.Local }

func (a localAlloc) Allocate(ctx context.Context, model string, hints compute.Hints) (string, json.RawMessage, error) {
	inst, err := a.L.Allocate(ctx, model, hints)
	if err != nil {
		return "", nil, err
	}
	spec, _ := json.Marshal(map[string]any{
		"pool_id": inst.PoolID, "gpu_type": inst.GPUType, "gpu_count": inst.GPUCount,
		"model": inst.Model, "node_name": inst.NodeName,
	})
	return inst.InstanceID, spec, nil
}

func (a localAlloc) Release(ctx context.Context, id string) error {
	_, err := a.L.Release(ctx, id)
	return err
}

// Cluster A has GPU (two nodes of four idle cards), storage and network;
// cluster B has more GPU and nothing else. Orders must go to A, say so on the
// job, hold their storage and network on A's targets, and put the GPU on a
// node of A.
func TestLiveJointClusterProvisioning(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// the migration is idempotent: a second run on the migrated schema is a no-op
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d: %v", i+1, err)
		}
	}
	for _, c := range [][2]string{{"provisioning_job", "cluster_ref"}, {"compute_instance", "node_name"}} {
		var n int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM information_schema.columns
			WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`, c[0], c[1]).Scan(&n); err != nil || n != 1 {
			t.Fatalf("column %s.%s: n=%d err=%v", c[0], c[1], n, err)
		}
	}

	ctx := context.Background()
	clock := &liveClock{t: time.Now()}
	book := &inventory.DB{SQL: st.DB, Now: clock.Now, NodeGPU: true}
	alloc := &compute.Local{Book: st, Nodes: book, NodeMode: true}
	svc := NewService(NewStore(st.DB))
	svc.Now = clock.Now
	svc.Storage = ObservedStorage{Book: book}
	svc.Network = ObservedNetwork{Book: book}
	svc.Inventory = book
	svc.InventorySource = SourceReport
	svc.NodeGPU = true
	svc.Compute = localAlloc{L: alloc}

	gpus := func(prefix string, n int, node string) []inventory.GPUDevice {
		out := make([]inventory.GPUDevice, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, inventory.GPUDevice{
				NodeName: node, UUID: fmt.Sprintf("%s-%s-%d", prefix, node, i), Model: "H100", MemoryGB: 80, Status: inventory.GPUIdle,
			})
		}
		return out
	}
	apply := func(rep inventory.Report) {
		t.Helper()
		rep.ObservedAt = clock.Now()
		if err := book.Apply(ctx, rep); err != nil {
			t.Fatal(err)
		}
	}
	reportAll := func() {
		apply(inventory.Report{
			ClusterRef: "A",
			Storage:    []inventory.StorageTarget{{StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 1000, CapacityFreeGB: 1000, Reachable: true}},
			Network:    []inventory.NetworkTarget{{Fabric: "roce", NetworkID: "net-a", BandwidthMbps: 10000, Healthy: true}},
			GPUs:       append(gpus("A", 4, "a1"), gpus("A", 4, "a2")...),
		})
		apply(inventory.Report{ClusterRef: "B", GPUs: append(gpus("B", 8, "b1"), gpus("B", 8, "b2")...)})
	}
	reportAll()
	poolOf := map[string]int64{}
	for name, cap := range map[string]int{"A": 8, "B": 16} {
		res, err := st.DB.Exec(`INSERT INTO compute_pool (name, cluster_ref, gpu_type, capacity, status) VALUES (?, ?, 'H100', ?, 'active')`, "pool-"+name, name, cap)
		if err != nil {
			t.Fatal(err)
		}
		poolOf[name], _ = res.LastInsertId()
	}

	publish := func(code string) {
		t.Helper()
		if _, err := st.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', 0, 0, 10, 1, 'published', ?)`, code, code, clock.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	mk := func(code, typ, spec string) {
		t.Helper()
		sku, err := svc.CreateSKU(ctx, SKUWrite{
			SKUCode: code, Name: code, ResourceType: typ, BillingMode: BillSubscription, Status: StatusOffSale, Spec: []byte(spec),
		})
		if err != nil {
			t.Fatal(err)
		}
		publish(code)
		if _, err := st.DB.Exec(`UPDATE resource_sku SET status = 'on_sale' WHERE id = ?`, sku.ID); err != nil {
			t.Fatal(err)
		}
	}
	mk("gpu-4", TypeCompute, `{"gpu_type":"H100","gpu_count":4,"model":"m4"}`)
	mk("gpu-8", TypeCompute, `{"gpu_type":"H100","gpu_count":8,"model":"m8"}`)
	mk("sto-100", TypeStorage, `{"capacity_gb":100,"storage_class":"vast"}`)
	mk("net-100", TypeNetwork, `{"bandwidth_mbps":100,"fabric":"roce","network_id":"net-a"}`)

	order := func(no string, codes ...string) error {
		items := make([]PlanItem, 0, len(codes))
		for _, c := range codes {
			items = append(items, PlanItem{SKUCode: c, Quantity: decimal.NewFromInt(1)})
		}
		return svc.RunProvisioning(ctx, PaidOrder{OrderNo: no, TenantID: 1, Items: items})
	}
	units := func(code string) int {
		t.Helper()
		sku, err := svc.Store.GetSKUByCode(ctx, code)
		if err != nil {
			t.Fatal(err)
		}
		v := svc.inventoryOf(ctx, sku)
		if v == nil || v.Source != SourceReport {
			t.Fatalf("%s: not a node-level view: %+v", code, v)
		}
		return v.Available
	}

	// shelf: A has 2 four-card nodes, B 2 eight-card nodes: gpu-4 -> 2 + 4, gpu-8 -> 0 + 2
	if got := units("gpu-4"); got != 6 {
		t.Fatalf("gpu-4 shelf units %d, want 6", got)
	}
	if got := units("gpu-8"); got != 2 {
		t.Fatalf("gpu-8 shelf units %d, want 2", got)
	}

	// precheck: an eight-card order has no cluster that can sell GPU, storage and network together
	_, err = svc.PreviewPlan(ctx, []string{"gpu-8", "sto-100", "net-100"}, 0, true)
	if !errors.Is(err, ErrNoJointCluster) {
		t.Fatalf("eight cards precheck: %v", err)
	}
	for _, want := range []string{"集群 A 缺 GPU（gpu-8", "集群 B 缺"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q lacks %q", err.Error(), want)
		}
	}
	if status, code, _ := MapError(err); status != 400 || code != httperr.CodeNoJointCluster {
		t.Fatalf("mapped to %d %s", status, code)
	}
	if _, err := svc.PreviewPlan(ctx, []string{"gpu-4", "sto-100", "net-100"}, 0, true); err != nil {
		t.Fatalf("four cards precheck: %v", err)
	}

	// two purchases of the same SKU: the second is the same pool, the same model
	targetCluster := func(kind, table string) []string {
		t.Helper()
		rows, err := st.DB.Query(`SELECT t.cluster_ref FROM inventory_hold h JOIN `+table+` t ON t.id = h.target_id WHERE h.kind = ?`, kind)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		return out
	}
	for i, no := range []string{"O-JOINT-1", "O-JOINT-2"} {
		if err := order(no, "gpu-4", "sto-100", "net-100"); err != nil {
			t.Fatalf("order %d: %v", i+1, err)
		}
		job, err := svc.Store.GetJobByOrder(ctx, no)
		if err != nil || job.Status != JobActive {
			t.Fatalf("job %+v %v", job, err)
		}
		if job.ClusterRef != "A" {
			t.Fatalf("order %d job.cluster_ref=%q, want A", i+1, job.ClusterRef)
		}
		if dto := job.ToDTO(); dto.ClusterRef != "A" {
			t.Fatalf("job dto cluster_ref=%q", dto.ClusterRef)
		}
	}
	rows, err := st.DB.Query(`SELECT i.pool_id, i.node_name FROM compute_instance i WHERE i.status IN ('creating','running') ORDER BY i.node_name`)
	if err != nil {
		t.Fatal(err)
	}
	var nodes []string
	for rows.Next() {
		var pid int64
		var node string
		if err := rows.Scan(&pid, &node); err != nil {
			t.Fatal(err)
		}
		if pid != poolOf["A"] {
			t.Fatalf("GPU landed in pool %d, want A's pool %d", pid, poolOf["A"])
		}
		nodes = append(nodes, node)
	}
	rows.Close()
	if strings.Join(nodes, ",") != "a1,a2" {
		t.Fatalf("GPU nodes %v, want one instance on each of a1 and a2", nodes)
	}
	for _, c := range append(targetCluster(inventory.KindStorage, "cluster_storage"), targetCluster(inventory.KindNetwork, "cluster_network")...) {
		if c != "A" {
			t.Fatalf("a hold targets cluster %q, want A", c)
		}
	}
	if n := len(targetCluster(inventory.KindStorage, "cluster_storage")) + len(targetCluster(inventory.KindNetwork, "cluster_network")); n != 4 {
		t.Fatalf("%d holds, want 2 storage + 2 network", n)
	}

	// A's nodes are full now: a third purchase is refused up front and names GPU
	if got := units("gpu-4"); got != 4 {
		t.Fatalf("after two orders gpu-4 has %d units, want B's 4", got)
	}
	_, err = svc.PreviewPlan(ctx, []string{"gpu-4", "sto-100", "net-100"}, 0, true)
	if !errors.Is(err, ErrNoJointCluster) || !strings.Contains(err.Error(), "集群 A 缺 GPU") {
		t.Fatalf("third purchase precheck: %v", err)
	}

	// a release gives the node back
	job, _ := svc.Store.GetJobByOrder(ctx, "O-JOINT-1")
	insts, _ := svc.Store.ListInstancesByProvisioning(ctx, job.ProvisioningID)
	for _, in := range insts {
		if _, err := svc.ReleaseInstance(ctx, in.InstanceID); err != nil {
			t.Fatalf("release %s: %v", in.InstanceID, err)
		}
	}
	if _, err := svc.PreviewPlan(ctx, []string{"gpu-4", "sto-100", "net-100"}, 0, true); err != nil {
		t.Fatalf("after release: %v", err)
	}

	// a stale GPU report sells nothing, and says stale rather than sold out
	clock.t = clock.t.Add(5 * time.Minute)
	_, err = svc.PreviewPlan(ctx, []string{"gpu-4", "sto-100", "net-100"}, 0, true)
	if !errors.Is(err, ErrInventoryStale) {
		t.Fatalf("stale precheck: %v", err)
	}
	if err := order("O-JOINT-STALE", "gpu-4", "sto-100", "net-100"); err == nil || !errors.Is(err, ErrInventory) {
		t.Fatalf("a stale book must refuse the order as inventory: %v", err)
	}
	failed, err := svc.Store.GetJobByOrder(ctx, "O-JOINT-STALE")
	if err != nil || failed.Status == JobActive {
		t.Fatalf("stale order job %+v %v", failed, err)
	}
}
