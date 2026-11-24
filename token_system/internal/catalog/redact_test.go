package catalog

import (
	"encoding/json"
	"strings"
	"testing"

	"token_system/internal/inventory"
	"token_system/internal/redact"
)

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestJobForTenantHidesClusterAndNodeEverywhere(t *testing.T) {
	job := Job{
		ProvisioningID: "p1", OrderID: "o1", TenantID: 9, Status: JobRolledBack, ClusterRef: "secret-A",
		RollbackReason: "没有任何集群能提供存储。" + redact.DetailMark + "集群 secret-A 缺 存储",
		PlanJSON:       json.RawMessage(`{"items":[{"sku_code":"gpu","spec":{"gpu_count":4,"cluster_ref":"secret-A"}}]}`),
		Instances: []Instance{{
			InstanceID: "i1", TenantID: 9, ClusterRef: "secret-A",
			SpecJSON: json.RawMessage(`{"pool_id":3,"node_name":"secret-node","cluster_ref":"secret-A","gpu_count":4}`),
		}},
		Steps: []Step{{
			Seq: 3, Kind: StepKindProvision, ResourceType: TypeCompute, Name: "GPU", Status: StepFailed,
			ErrorMessage:    "容量不足。" + redact.DetailMark + "集群 secret-A",
			CompensateError: "释放失败。" + redact.DetailMark + "节点 secret-node",
		}},
	}
	tenant := mustMarshal(t, job.ToDTO().ForTenant())
	for _, leaked := range []string{"secret-A", "secret-node", "cluster_ref", "node_name", redact.DetailMark} {
		if strings.Contains(tenant, leaked) {
			t.Fatalf("%q reached the tenant: %s", leaked, tenant)
		}
	}
	for _, kept := range []string{"没有任何集群能提供存储。", `"pool_id":3`, `"gpu_count":4`, `"instance_id":"i1"`, "容量不足。", "释放失败。"} {
		if !strings.Contains(tenant, kept) {
			t.Fatalf("%q was lost: %s", kept, tenant)
		}
	}
	// the platform's own DTO is untouched, and ForTenant did not edit it in place
	platform := mustMarshal(t, job.ToDTO())
	for _, want := range []string{"secret-A", "secret-node", redact.DetailMark} {
		if !strings.Contains(platform, want) {
			t.Fatalf("the platform lost %q: %s", want, platform)
		}
	}
	dto := job.ToDTO()
	_ = dto.ForTenant()
	if dto.ClusterRef != "secret-A" || dto.Instances[0].ClusterRef != "secret-A" {
		t.Fatal("ForTenant changed the DTO it was called on")
	}
	if !strings.Contains(dto.Steps[0].ErrorMessage, "secret-A") || !strings.Contains(dto.Steps[0].CompensateError, "secret-node") {
		t.Fatal("ForTenant changed the step texts it was called on")
	}
}

func TestSKUForTenantDropsTargetsAndSpecCluster(t *testing.T) {
	sku := SKUDTO{
		SKUCode: "sto", Spec: json.RawMessage(`{"capacity_gb":100,"cluster_ref":"secret-A"}`),
		Inventory: &InventoryView{
			Kind: "report", Source: SourceReport, Available: 7,
			Targets: []InventoryTargetView{{ClusterRef: "secret-A", Name: "secret-node", SellableUnits: 7}},
		},
	}
	got := sku.ForTenant()
	raw := mustMarshal(t, got)
	if strings.Contains(raw, "secret-") || strings.Contains(raw, "cluster_ref") {
		t.Fatalf("leaked: %s", raw)
	}
	if got.Inventory == nil || got.Inventory.Available != 7 || got.Inventory.Source != SourceReport {
		t.Fatalf("the stock a buyer needs was lost: %+v", got.Inventory)
	}
	if len(sku.Inventory.Targets) != 1 {
		t.Fatal("ForTenant edited the shared inventory view")
	}
}

func TestSaleTargetsForTenantKeepsOnlyWhatTheOrderPageUses(t *testing.T) {
	in := SaleTargets{
		Models: []string{"m"}, InventorySource: SourceReport,
		Pools:   []PoolTarget{{ID: 3, Name: "pool-secret-A", GPUType: "H100", Capacity: 8}},
		Storage: []SaleTargetBrief{{ClusterRef: "secret-A", Name: "vast"}},
		Network: []SaleTargetBrief{{ClusterRef: "secret-A", Name: "roce"}},
	}
	got := in.ForTenant()
	if strings.Contains(mustMarshal(t, got), "secret-A") {
		t.Fatalf("leaked: %s", mustMarshal(t, got))
	}
	if len(got.Models) != 1 || len(got.Pools) != 1 || got.Pools[0].ID != 3 || got.InventorySource != SourceReport {
		t.Fatalf("models, pool ids and the source must stay: %+v", got)
	}
	if in.Pools[0].Name != "pool-secret-A" {
		t.Fatal("ForTenant edited the caller's pools")
	}
}

func TestPlanForTenantScrubsItemSpecs(t *testing.T) {
	plan := []PlanItem{{SKUCode: "g", SpecJSON: json.RawMessage(`{"gpu_count":4,"cluster_ref":"secret-A"}`)}}
	got := ScrubPlanForTenant(plan)
	if strings.Contains(string(got[0].SpecJSON), "secret-A") || !strings.Contains(string(got[0].SpecJSON), "gpu_count") {
		t.Fatalf("spec %s", got[0].SpecJSON)
	}
	if !strings.Contains(string(plan[0].SpecJSON), "secret-A") {
		t.Fatal("the plan the order runs on was edited")
	}
}

// The no-joint-cluster error is readable by a tenant once the platform detail
// is cut: it still says which kind of resource is the problem, and names no
// cluster.
func TestNoJointClusterErrorHasAPublicPart(t *testing.T) {
	f := factsOf(true, true,
		[]inventory.StorageTarget{target(1, "secret-B", 1000, reportNow)},
		[]inventory.NetworkTarget{netTarget(1, "secret-B", 1000)},
		[]inventory.GPUGroup{gpuGroup("secret-A", "a1", 8, true)}, pool(1, "secret-A", 8, 0))
	_, err := chooseCluster(orderItems(4), f, "")
	if err == nil {
		t.Fatal("expected an error")
	}
	full := err.Error()
	public := redact.PublicText(full)
	if !strings.Contains(full, "secret-A") || !strings.Contains(full, "secret-B") {
		t.Fatalf("the platform text must name the clusters: %s", full)
	}
	if strings.Contains(public, "secret-") {
		t.Fatalf("the public text names a cluster: %s", public)
	}
	for _, want := range []string{"没有", "GPU", "存储"} {
		if !strings.Contains(public, want) {
			t.Fatalf("the public text %q does not say %q", public, want)
		}
	}
	// the mapped HTTP message keeps the detail for the platform; the HTTP layer cuts it for tenants
	_, code, msg := MapError(err)
	if code != "NO_JOINT_CLUSTER" || strings.Contains(redact.PublicText(msg), "secret-") || !strings.Contains(redact.PublicText(msg), "涉及：GPU、存储、网络") {
		t.Fatalf("mapped %s %q", code, msg)
	}
}
