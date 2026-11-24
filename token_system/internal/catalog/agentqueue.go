package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"token_system/internal/clustertask"
	"token_system/internal/inventory"
)

// Queue-backed provisioning (batch 5B). When Service.Tasks is set, each GPU,
// storage and network step is written to the cluster task queue. The caller
// returns while the task is open; RunAgentDriver continues from the step
// rows. It does not talk to Kubernetes, VAST or UFM. With Tasks left nil,
// createOne keeps using Compute / Storage / Network exactly as before.

type provisionStepKey struct{}

func withProvisionStep(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, provisionStepKey{}, id)
}

func provisionStepFrom(ctx context.Context) int64 {
	id, _ := ctx.Value(provisionStepKey{}).(int64)
	return id
}

func (s *Service) agentOn() bool {
	return s != nil && s.Tasks != nil
}

func (s *Service) agentWait() time.Duration {
	if s != nil && s.TaskWait > 0 {
		if s.TaskWait > clustertask.MaxDeadline {
			return clustertask.MaxDeadline
		}
		return s.TaskWait
	}
	return clustertask.DefaultDeadline
}

func (s *Service) taskWindow() (now, deadline time.Time, lease time.Duration) {
	wait := s.agentWait()
	now = time.Now().Truncate(time.Millisecond)
	deadline = now.Add(wait).Truncate(time.Millisecond)
	if !deadline.After(now) {
		deadline = now.Add(time.Millisecond)
	}
	lease = wait.Truncate(time.Second)
	if lease < time.Second {
		lease = time.Second
	}
	if lease > clustertask.MaxLease {
		lease = clustertask.MaxLease
	}
	return now, deadline, lease
}

func (s *Service) agentProvision(ctx context.Context, job Job, sku SKU, spec Spec, qty int) (string, json.RawMessage, error) {
	stepID := provisionStepFrom(ctx)
	if stepID <= 0 {
		return "", nil, fmt.Errorf("%w: 开通步骤还没有编号，不能交给代理", ErrInvalid)
	}
	cluster := strings.TrimSpace(inventory.ClusterFrom(ctx))
	if cluster == "" {
		return "", nil, fmt.Errorf("%w: 开通任务没有集群，不能交给代理", ErrInvalid)
	}
	kind, err := deployKind(sku.ResourceType)
	if err != nil {
		return "", nil, err
	}
	taskID := provisionTaskID(job.ProvisioningID, stepID)
	id := agentInstanceID(sku.ResourceType, taskID)
	model := strings.TrimSpace(spec.Model)
	if model == "" {
		model = strings.TrimSpace(spec.PublicModel)
	}
	if model == "" {
		model = sku.SKUCode
	}
	gpu := spec.GPUCount
	if gpu <= 0 {
		gpu = qty
	}
	if gpu <= 0 {
		gpu = 1
	}
	raw, err := json.Marshal(map[string]any{
		"instance_id":     id,
		"tenant_id":       job.TenantID,
		"sku_code":        sku.SKUCode,
		"provisioning_id": job.ProvisioningID,
		"resource_type":   sku.ResourceType,
		"model":           model,
		"gpu_count":       gpu,
		"gpu_type":        spec.GPUType,
		"capacity_gb":     spec.CapacityGB,
		"bandwidth_mbps":  spec.BandwidthMbps,
		"pool_id":         spec.PoolID,
		"storage_class":   spec.StorageClass,
		"fabric":          spec.Fabric,
		"network_id":      spec.NetworkID,
		"cluster_ref":     cluster,
		"order_id":        strings.TrimSpace(job.OrderID),
	})
	if err != nil {
		return "", nil, err
	}
	now, deadline, lease := s.taskWindow()
	if _, err := s.Tasks.Enqueue(ctx, clustertask.EnqueueRequest{
		TaskID:     taskID,
		ClusterRef: cluster,
		Kind:       kind,
		Params:     raw,
		Lease:      lease,
		DeadlineAt: deadline,
		Now:        now,
	}); err != nil {
		return "", nil, err
	}
	return s.agentPolled(ctx, cluster, id, taskID)
}

// errAgentHold means the cluster task is queued and the caller should return.
// The driver reads the result on a later turn. It is not a failure.
var errAgentHold = errors.New("cluster task is still open")

func (s *Service) agentPolled(ctx context.Context, cluster, instanceID, taskID string) (string, json.RawMessage, error) {
	task, err := s.Tasks.Get(ctx, taskID)
	if err != nil {
		return instanceID, nil, err
	}
	switch task.Status {
	case clustertask.StatusSucceeded:
		return instanceID, agentSpec(cluster, instanceID, task.Result), nil
	case clustertask.StatusFailed:
		msg := strings.TrimSpace(task.Error)
		if msg == "" {
			msg = "代理没有说明原因"
		}
		return instanceID, nil, fmt.Errorf("%w: 代理执行失败：%s", ErrInventory, msg)
	case clustertask.StatusTimedOut:
		return instanceID, nil, fmt.Errorf("%w: 集群任务超时，没有收到代理回写", ErrInventory)
	default:
		return instanceID, nil, errAgentHold
	}
}

// enqueueAgentRelease queues a release and returns the stored task.
// A timed_out, failed or cancelled release is reopened so an explicit retry
// can dispatch it again. A pending or claimed release is left as it is.
// This does not wait for the agent.
func (s *Service) enqueueAgentRelease(ctx context.Context, cluster, resourceType, instanceID string, tenantID int64) (clustertask.Task, error) {
	if !s.agentOn() {
		return clustertask.Task{}, nil
	}
	cluster = strings.TrimSpace(cluster)
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return clustertask.Task{}, fmt.Errorf("%w: 没有实例编号，不能释放", ErrInvalid)
	}
	if cluster == "" {
		return clustertask.Task{}, fmt.Errorf("%w: 开通任务没有集群，不能交给代理", ErrInvalid)
	}
	kind, err := releaseKind(resourceType)
	if err != nil {
		return clustertask.Task{}, err
	}
	raw, err := releaseTaskParams(instanceID, tenantID)
	if err != nil {
		return clustertask.Task{}, err
	}
	now, deadline, lease := s.taskWindow()
	task, err := s.Tasks.Enqueue(ctx, clustertask.EnqueueRequest{
		TaskID:     clustertask.ReleaseTaskID(instanceID),
		ClusterRef: cluster,
		Kind:       kind,
		Params:     raw,
		Lease:      lease,
		DeadlineAt: deadline,
		Now:        now,
	})
	if err != nil {
		return clustertask.Task{}, err
	}
	switch task.Status {
	case clustertask.StatusTimedOut, clustertask.StatusFailed, clustertask.StatusCancelled:
		return s.Tasks.RenewRelease(ctx, task.TaskID, deadline, now)
	default:
		return task, nil
	}
}

func (s *Service) agentRelease(ctx context.Context, cluster, resourceType, instanceID string, tenantID int64) error {
	// The caller is still on the phone (force release, compensation). A
	// disconnect must not drop a delete that is already queued.
	task, err := s.enqueueAgentRelease(context.WithoutCancel(ctx), cluster, resourceType, instanceID, tenantID)
	if err != nil {
		return err
	}
	if task.Status == clustertask.StatusSucceeded || task.TaskID == "" {
		return nil
	}
	_, err = s.waitTask(context.WithoutCancel(ctx), task.TaskID, task.DeadlineAt)
	return err
}

func (s *Service) waitTask(ctx context.Context, id string, deadline time.Time) (clustertask.Task, error) {
	poll := 200 * time.Millisecond
	if s.agentWait() <= 2*time.Second {
		poll = 20 * time.Millisecond
	}
	for {
		task, err := s.Tasks.Get(ctx, id)
		if err != nil {
			return clustertask.Task{}, err
		}
		switch task.Status {
		case clustertask.StatusSucceeded:
			return task, nil
		case clustertask.StatusFailed:
			msg := strings.TrimSpace(task.Error)
			if msg == "" {
				msg = "代理没有说明原因"
			}
			return task, fmt.Errorf("%w: 代理执行失败：%s", ErrInventory, msg)
		case clustertask.StatusTimedOut:
			return task, fmt.Errorf("%w: 集群任务超时，没有收到代理回写", ErrInventory)
		}
		if !time.Now().Before(deadline) {
			return task, fmt.Errorf("%w: 集群任务超时，没有收到代理回写", ErrInventory)
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return clustertask.Task{}, ctx.Err()
		case <-timer.C:
		}
	}
}

func deployKind(resourceType string) (string, error) {
	switch resourceType {
	case TypeCompute:
		return clustertask.KindGPUDeploy, nil
	case TypeStorage:
		return clustertask.KindStorageCreate, nil
	case TypeNetwork:
		return clustertask.KindNetworkAttach, nil
	default:
		return "", fmt.Errorf("%w: 这种资源不交给集群代理", ErrInvalid)
	}
}

func releaseKind(resourceType string) (string, error) {
	switch resourceType {
	case TypeCompute:
		return clustertask.KindGPURelease, nil
	case TypeStorage:
		return clustertask.KindStorageRelease, nil
	case TypeNetwork:
		return clustertask.KindNetworkRelease, nil
	default:
		return "", fmt.Errorf("%w: 这种资源不交给集群代理", ErrInvalid)
	}
}

func releaseTaskParams(instanceID string, tenantID int64) (json.RawMessage, error) {
	obj := map[string]any{"instance_id": strings.TrimSpace(instanceID)}
	if tenantID > 0 {
		obj["tenant_id"] = tenantID
	}
	return json.Marshal(obj)
}

func agentInstanceID(resourceType, taskID string) string {
	sum := sha256.Sum256([]byte(taskID))
	suffix := hex.EncodeToString(sum[:8])
	switch resourceType {
	case TypeCompute:
		return "gpu-" + suffix
	case TypeStorage:
		return "st-" + suffix
	default:
		return "net-" + suffix
	}
}

func provisionTaskID(provisioningID string, stepID int64) string {
	return queueTaskID("p.", fmt.Sprintf("%s.%d", strings.TrimSpace(provisioningID), stepID))
}

func queueTaskID(prefix, body string) string {
	id := prefix + body
	if taskIDOK(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return prefix + hex.EncodeToString(sum[:16])
}

func taskIDOK(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == ':' || r == '-':
		default:
			return false
		}
	}
	return true
}

func agentSpec(cluster, instanceID string, result json.RawMessage) json.RawMessage {
	obj := map[string]any{}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &obj)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	ref, _ := obj["cluster_ref"].(string)
	if strings.TrimSpace(ref) == "" {
		obj["cluster_ref"] = cluster
	}
	obj["instance_id"] = instanceID
	raw, err := json.Marshal(obj)
	if err != nil {
		raw, _ = json.Marshal(map[string]any{"instance_id": instanceID, "cluster_ref": cluster})
	}
	return raw
}
