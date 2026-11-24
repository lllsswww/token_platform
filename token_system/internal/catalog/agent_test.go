package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"token_system/internal/clustertask"
	"token_system/internal/inventory"
)

func TestAgentProvisionNeedsAClusterAndAStep(t *testing.T) {
	svc := NewService(nil)
	svc.Tasks = clustertask.NewMemory()
	job := Job{ProvisioningID: "PRV0123456789abcdef", TenantID: 3}
	sku := SKU{SKUCode: "gpu-a", ResourceType: TypeCompute}
	_, _, err := svc.agentProvision(context.Background(), job, sku, Spec{}, 1)
	if err == nil || !strings.Contains(err.Error(), "开通步骤还没有编号") {
		t.Fatalf("missing step: %v", err)
	}
	ctx := inventory.WithCluster(withProvisionStep(context.Background(), 4), "   ")
	_, _, err = svc.agentProvision(ctx, job, sku, Spec{}, 1)
	if err == nil || !strings.Contains(err.Error(), "没有集群") {
		t.Fatalf("missing cluster: %v", err)
	}
}

func TestAgentEnqueueReturnsBeforeTheWriteback(t *testing.T) {
	mem := clustertask.NewMemory()
	svc := NewService(nil)
	svc.Tasks = mem
	svc.TaskWait = 3 * time.Second
	ctx := inventory.WithCluster(withProvisionStep(context.Background(), 7), "cluster-a")
	job := Job{ProvisioningID: "PRV0123456789abcdef", TenantID: 3}
	sku := SKU{SKUCode: "gpu-a", ResourceType: TypeCompute}

	id, spec, err := svc.agentProvision(ctx, job, sku, Spec{Model: "m", GPUCount: 1}, 1)
	if !errors.Is(err, errAgentHold) {
		t.Fatalf("enqueue should return before the writeback: %v", err)
	}
	if spec != nil || !strings.HasPrefix(id, "gpu-") {
		t.Fatalf("id %q spec %s", id, spec)
	}
	task, _, err := mem.Claim(context.Background(), clustertask.ClaimRequest{Cluster: "cluster-a", Owner: "mock"})
	if err != nil || task.Kind != clustertask.KindGPUDeploy {
		t.Fatalf("claim %+v %v", task, err)
	}
	out, _ := json.Marshal(map[string]any{"provider": "mock", "kind": task.Kind, "task_id": task.TaskID})
	if _, _, err := mem.Finish(context.Background(), clustertask.FinishRequest{
		Cluster: "cluster-a", Owner: "mock", TaskID: task.TaskID, Status: clustertask.StatusSucceeded, Outputs: out,
	}); err != nil {
		t.Fatal(err)
	}
	id2, spec, err := svc.agentProvision(ctx, job, sku, Spec{Model: "m", GPUCount: 1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if id2 != id {
		t.Fatalf("second call id %s, first %s", id2, id)
	}
	if !strings.Contains(string(spec), `"provider":"mock"`) || !strings.Contains(string(spec), `"cluster_ref":"cluster-a"`) {
		t.Fatalf("spec %s", spec)
	}
}

func TestAgentProvisionTimeoutNamesTheInstance(t *testing.T) {
	mem := clustertask.NewMemory()
	svc := NewService(nil)
	svc.Tasks = mem
	svc.TaskWait = 200 * time.Millisecond
	ctx := inventory.WithCluster(withProvisionStep(context.Background(), 4), "cluster-a")
	id, _, err := svc.agentProvision(ctx, Job{ProvisioningID: "PRV0123456789abcdef", TenantID: 3}, SKU{SKUCode: "gpu-a", ResourceType: TypeCompute}, Spec{}, 1)
	if !errors.Is(err, errAgentHold) || !strings.HasPrefix(id, "gpu-") {
		t.Fatalf("enqueue id %q err %v", id, err)
	}
	time.Sleep(250 * time.Millisecond)
	id, _, err = svc.agentProvision(ctx, Job{ProvisioningID: "PRV0123456789abcdef", TenantID: 3}, SKU{SKUCode: "gpu-a", ResourceType: TypeCompute}, Spec{}, 1)
	if err == nil || !strings.Contains(err.Error(), "集群任务超时，没有收到代理回写") {
		t.Fatalf("err = %v", err)
	}
	if !strings.HasPrefix(id, "gpu-") {
		t.Fatalf("timeout dropped the instance id %q", id)
	}
	got, gerr := mem.Get(context.Background(), "p.PRV0123456789abcdef.4")
	if gerr != nil {
		t.Fatal(gerr)
	}
	if got.Status != clustertask.StatusTimedOut {
		t.Fatalf("task status %s, want timed_out", got.Status)
	}
}
