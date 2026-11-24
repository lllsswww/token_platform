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
	"token_system/internal/inventory"
	"token_system/internal/store"
	"token_system/internal/testdb"

	"github.com/shopspring/decimal"
)

// Needs a MySQL server (see report_live_test.go for MYSQL_DSN):
//
//	go test -tags live ./internal/catalog -run LiveProvisioningSteps -v

// failAlloc refuses every GPU after the cluster has already been chosen, so
// the network and storage steps have already succeeded.
type failAlloc struct{}

func (failAlloc) Allocate(context.Context, string, compute.Hints) (string, json.RawMessage, error) {
	return "", nil, errors.New("gpu: 容量不足")
}

func (failAlloc) Release(context.Context, string) error { return nil }

func TestLiveProvisioningSteps(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i := 0; i < 2; i++ {
		if err := st.Migrate(); err != nil {
			t.Fatalf("migrate #%d: %v", i+1, err)
		}
	}
	var tables int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM information_schema.tables
		WHERE table_schema = DATABASE() AND table_name = 'provisioning_step'`).Scan(&tables); err != nil || tables != 1 {
		t.Fatalf("provisioning_step tables=%d err=%v", tables, err)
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
	svc.Compute = failAlloc{}

	gpus := make([]inventory.GPUDevice, 0, 4)
	for i := 0; i < 4; i++ {
		gpus = append(gpus, inventory.GPUDevice{
			NodeName: "a1", UUID: fmt.Sprintf("A-a1-%d", i), Model: "H100", MemoryGB: 80, Status: inventory.GPUIdle,
		})
	}
	if err := book.Apply(ctx, inventory.Report{
		ClusterRef: "A",
		ObservedAt: clock.Now(),
		Storage:    []inventory.StorageTarget{{StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 1000, CapacityFreeGB: 1000, Reachable: true}},
		Network:    []inventory.NetworkTarget{{Fabric: "roce", NetworkID: "net-a", BandwidthMbps: 10000, Healthy: true}},
		GPUs:       gpus,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO compute_pool (name, cluster_ref, gpu_type, capacity, status) VALUES ('pool-A', 'A', 'H100', 4, 'active')`); err != nil {
		t.Fatal(err)
	}

	mk := func(code, name, typ, spec string) {
		t.Helper()
		sku, err := svc.CreateSKU(ctx, SKUWrite{
			SKUCode: code, Name: name, ResourceType: typ, BillingMode: BillSubscription, Status: StatusOffSale, Spec: []byte(spec),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`
			INSERT INTO price_plan (public_model, sku_code, currency, input_price, output_price, unit_price, version, status, effective_from)
			VALUES (?, ?, 'CNY', 0, 0, 10, 1, 'published', ?)`, code, code, clock.Now().Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`UPDATE resource_sku SET status = 'on_sale' WHERE id = ?`, sku.ID); err != nil {
			t.Fatal(err)
		}
	}
	mk("net-100", "网络接入", TypeNetwork, `{"bandwidth_mbps":100,"fabric":"roce","network_id":"net-a"}`)
	mk("sto-100", "并行存储", TypeStorage, `{"capacity_gb":100,"storage_class":"vast"}`)
	mk("gpu-4", "GPU 推理", TypeCompute, `{"gpu_type":"H100","gpu_count":4,"model":"m4"}`)

	order := PaidOrder{OrderNo: "O-STEPS", TenantID: 1, Items: []PlanItem{
		{SKUCode: "gpu-4", Quantity: decimal.NewFromInt(1)},
		{SKUCode: "sto-100", Quantity: decimal.NewFromInt(1)},
		{SKUCode: "net-100", Quantity: decimal.NewFromInt(1)},
	}}
	if err := svc.RunProvisioning(ctx, order); err == nil || !strings.Contains(err.Error(), "容量不足") {
		t.Fatalf("first run err = %v, want the GPU failure", err)
	}
	job, err := svc.Store.GetJobByOrder(ctx, order.OrderNo)
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != JobRolledBack {
		t.Fatalf("status after the failed run: %s (%s)", job.Status, job.RollbackReason)
	}
	failed, err := svc.Store.ListSteps(ctx, job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	assertProvisionOrder(t, failed, 0, map[string]stepExpect{
		TypeNetwork: {status: StepSucceeded, compensate: StepCompensateOK},
		TypeStorage: {status: StepSucceeded, compensate: StepCompensateOK},
		TypeCompute: {status: StepFailed, errHas: "容量不足"},
	})

	svc.Compute = localAlloc{L: alloc}
	if _, err := svc.Retry(ctx, job.ProvisioningID); err != nil {
		t.Fatalf("retry: %v", err)
	}
	again, err := svc.Store.GetJob(ctx, job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != JobActive {
		t.Fatalf("status after retry: %s (%s)", again.Status, again.RollbackReason)
	}
	all, err := svc.Store.ListSteps(ctx, job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) <= len(failed) {
		t.Fatalf("retry dropped or replaced steps: before %d after %d", len(failed), len(all))
	}
	for i, st := range failed {
		if all[i].ID != st.ID || all[i].Status != st.Status || all[i].ErrorMessage != st.ErrorMessage {
			t.Fatalf("step %d changed after retry: %+v -> %+v", st.Seq, st, all[i])
		}
	}
	var prev int
	for _, st := range all {
		if st.Seq <= prev {
			t.Fatalf("seq went backwards: %d then %d", prev, st.Seq)
		}
		prev = st.Seq
	}
	assertProvisionOrder(t, all, 1, map[string]stepExpect{
		TypeNetwork: {status: StepSucceeded},
		TypeStorage: {status: StepSucceeded},
		TypeCompute: {status: StepSucceeded},
	})
}

type stepExpect struct {
	status     string
	compensate string
	errHas     string
}

func assertProvisionOrder(t *testing.T, steps []Step, attempt int, want map[string]stepExpect) {
	t.Helper()
	var got []Step
	for _, st := range steps {
		if st.Kind == StepKindProvision && st.Attempt == attempt {
			got = append(got, st)
		}
	}
	order := []string{TypeNetwork, TypeStorage, TypeCompute}
	if len(got) != len(order) {
		t.Fatalf("attempt %d provision steps %+v, want network, storage, compute", attempt, got)
	}
	for i, typ := range order {
		st := got[i]
		exp := want[typ]
		if st.ResourceType != typ || st.Status != exp.status {
			t.Fatalf("attempt %d step %d = %s %s, want %s %s", attempt, i, st.ResourceType, st.Status, typ, exp.status)
		}
		if st.CompensateStatus != exp.compensate {
			t.Fatalf("attempt %d %s compensate %q, want %q", attempt, typ, st.CompensateStatus, exp.compensate)
		}
		if exp.errHas != "" && !strings.Contains(st.ErrorMessage, exp.errHas) {
			t.Fatalf("attempt %d %s error %q lacks %q", attempt, typ, st.ErrorMessage, exp.errHas)
		}
		if exp.status == StepSucceeded && exp.errHas == "" && st.ErrorMessage != "" {
			t.Fatalf("attempt %d %s succeeded with an error %q", attempt, typ, st.ErrorMessage)
		}
	}
}
