package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"token_system/internal/clustertask"
	"token_system/internal/inventory"

	"github.com/shopspring/decimal"
)

// errAgentSpin means this turn finished a local step. The driver looks at the
// job again immediately. It does not leave advanceAgent.
var errAgentSpin = errors.New("provisioning step advanced")

// RunAgentDriver keeps PROVISIONING jobs moving until the agent writes back
// or the wait expires. The payment callback and the retry request return as
// soon as the tasks are queued; they do not sit on the phone.
func (s *Service) RunAgentDriver(ctx context.Context) {
	if !s.agentOn() {
		return
	}
	log.Printf("provision driver: agent queue")
	tick := time.NewTicker(s.driverTick())
	defer tick.Stop()
	for {
		if err := s.DriveOnce(ctx); err != nil && ctx.Err() == nil {
			log.Printf("provision driver: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) driverTick() time.Duration {
	if s.agentWait() <= 2*time.Second {
		return 20 * time.Millisecond
	}
	return 200 * time.Millisecond
}

// DriveOnce advances every open agent job once. A job that is still waiting
// stays PROVISIONING. Local provisioning (Tasks == nil) does nothing here.
func (s *Service) DriveOnce(ctx context.Context) error {
	if !s.agentOn() || s == nil || s.Store == nil {
		return nil
	}
	ids, err := s.Store.ListDrivingJobIDs(ctx, 50)
	if err != nil {
		return err
	}
	var first error
	for _, id := range ids {
		err := s.withProvisionLock(ctx, id, func(ctx context.Context) error {
			job, err := s.Store.GetJob(ctx, id)
			if err != nil || isForceReleased(job) {
				return err
			}
			if job.Status != JobPending && job.Status != JobProvisioning {
				return nil
			}
			plan := hydratedPlan(job.PlanJSON)
			fillPlanAmounts(plan)
			skus, err := s.Store.ListSKUs(ctx, "", "")
			if err != nil {
				return err
			}
			byCode := map[string]SKU{}
			for _, sku := range skus {
				byCode[sku.SKUCode] = sku
			}
			err = s.advanceAgent(ctx, job, plan, byCode)
			if errors.Is(err, errAgentHold) {
				return nil
			}
			return err
		})
		if err != nil && first == nil {
			first = err
		}
	}
	if err := s.settleUserReleases(ctx); err != nil && first == nil {
		first = err
	}
	return first
}

func (s *Service) advanceAgent(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU) error {
	job, err := s.openDrivingJob(ctx, job)
	if err != nil || job.Status != JobProvisioning {
		return err
	}
	limit := len(plan) + 8
	if limit < 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		if err := s.recallDeleted(ctx, job, plan, byCode); err != nil {
			return err
		}
		steps, err := s.Store.ListSteps(ctx, job.ProvisioningID)
		if err != nil {
			return err
		}
		if failed := failedProvision(steps, job.RetryCount); failed != nil {
			err = s.continueRollback(ctx, job, plan, byCode, steps, failed)
		} else {
			err = s.advanceForward(ctx, &job, plan, byCode, steps)
		}
		if errors.Is(err, errAgentSpin) {
			continue
		}
		return err
	}
	return errAgentHold
}

// recallDeleted rolls back a provisioning job whose current attempt already
// has a live instance and a succeeded release. That happens when a delete
// lands after a late success was adopted. A still-failed step keeps the
// ordinary compensation path.
func (s *Service) recallDeleted(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU) error {
	steps, err := s.Store.ListSteps(ctx, job.ProvisioningID)
	if err != nil {
		return err
	}
	if failedProvision(steps, job.RetryCount) != nil {
		return nil
	}
	for _, step := range provisionSteps(steps, job.RetryCount) {
		if step.Status != StepSucceeded || !agentReleaseType(step.ResourceType) {
			continue
		}
		instanceID := agentInstanceID(step.ResourceType, provisionTaskID(job.ProvisioningID, step.ID))
		inst, err := s.Store.GetInstance(ctx, instanceID)
		if isNoRows(err) {
			continue
		}
		if err != nil {
			return err
		}
		if inst.Status != InstCreating && inst.Status != InstRunning {
			continue
		}
		rel, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(instanceID))
		if errors.Is(err, clustertask.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if rel.Status != clustertask.StatusSucceeded {
			continue
		}
		_ = s.markInstanceFailed(ctx, instanceID)
		if err := s.closeStep(ctx, step.ID, StepFailed, errors.New("代理在取消释放之后仍然删除了实例")); err != nil {
			return err
		}
		return errAgentSpin
	}
	return nil
}

// settleUserReleases finishes a console release of an active order once every
// agent delete has succeeded. It does not touch a job the saga still owns, and
// it does not touch force-release, which marks rows itself after it waits.
func (s *Service) settleUserReleases(ctx context.Context) error {
	if !s.agentOn() || s.Store == nil {
		return nil
	}
	tasks, err := s.Tasks.ListSucceededReleases(ctx, 100)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var first error
	for _, task := range tasks {
		id := clustertask.InstanceIDOf(task.Params)
		if id == "" {
			continue
		}
		inst, err := s.Store.GetInstance(ctx, id)
		if isNoRows(err) {
			continue
		}
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if inst.Status != InstRunning && inst.Status != InstCreating {
			continue
		}
		if seen[inst.ProvisioningID] {
			continue
		}
		seen[inst.ProvisioningID] = true
		err = s.withProvisionLock(ctx, inst.ProvisioningID, func(ctx context.Context) error {
			return s.completeQueuedRelease(ctx, inst.ProvisioningID)
		})
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *Service) completeQueuedRelease(ctx context.Context, provisioningID string) error {
	job, err := s.Store.GetJob(ctx, provisioningID)
	if err != nil || job.Status != JobActive || isForceReleased(job) {
		return err
	}
	peers, err := s.Store.ListInstancesByProvisioning(ctx, provisioningID)
	if err != nil {
		return err
	}
	pending := make([]Instance, 0, len(peers))
	for _, p := range peers {
		if p.Status != InstReleased {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	// A console release queues every peer. Mark them together only when every
	// delete has succeeded. A single late delete (the release was cancelled,
	// then the agent reported it anyway) has no sibling task: settle that
	// instance on its own so the others stay as they are.
	if s.releasesQueued(ctx, pending) {
		if !s.releasesSucceeded(ctx, pending) {
			return nil
		}
		_, err = s.commitRelease(ctx, pending[0].InstanceID, pending)
		return err
	}
	done := make([]Instance, 0, len(pending))
	for _, p := range pending {
		if !agentReleaseType(p.ResourceType) {
			continue
		}
		task, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(p.InstanceID))
		if errors.Is(err, clustertask.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if task.Status == clustertask.StatusSucceeded {
			done = append(done, p)
		}
	}
	if len(done) == 0 {
		return nil
	}
	_, err = s.commitRelease(ctx, done[0].InstanceID, done)
	return err
}

func (s *Service) releasesQueued(ctx context.Context, pending []Instance) bool {
	saw := false
	for _, p := range pending {
		if !agentReleaseType(p.ResourceType) {
			continue
		}
		saw = true
		if _, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(p.InstanceID)); err != nil {
			return false
		}
	}
	return saw
}

func (s *Service) openDrivingJob(ctx context.Context, job Job) (Job, error) {
	stored, err := s.Store.GetJob(ctx, job.ProvisioningID)
	if err != nil {
		return Job{}, err
	}
	if stored.Status == JobActive || isForceReleased(stored) {
		return stored, nil
	}
	if job.RetryCount < stored.RetryCount {
		job.RetryCount = stored.RetryCount
	}
	if stored.Status == JobProvisioning && job.RetryCount == stored.RetryCount {
		return stored, nil
	}
	if stored.Status == JobPending && job.RetryCount == stored.RetryCount {
		job = stored
	} else {
		job.PlanJSON = stored.PlanJSON
		job.OrderID = stored.OrderID
		job.TenantID = stored.TenantID
		job.ClusterRef = stored.ClusterRef
	}
	job.Status = JobProvisioning
	job.RollbackReason = ""
	job.HasFinished = false
	job.StartedAt = s.now()
	job.HasStarted = true
	if err := s.Store.UpdateJob(ctx, job); err != nil {
		return Job{}, err
	}
	return job, nil
}

func (s *Service) advanceForward(ctx context.Context, job *Job, plan []PlanItem, byCode map[string]SKU, steps []Step) error {
	if !stepDone(steps, job.RetryCount, StepKindCheck, "") {
		return s.runLocalStep(ctx, *job, steps, StepKindCheck, "", "", "校验绑定", func() error {
			maps, err := s.Store.ListMappings(ctx, true)
			if err != nil {
				return err
			}
			return ValidateBinding(plan, maps)
		})
	}
	if !stepDone(steps, job.RetryCount, StepKindCluster, "") {
		return s.ensureCluster(ctx, job, plan, byCode, steps)
	}
	ctx = inventory.WithCluster(ctx, job.ClusterRef)
	ordered := orderedPlan(plan)
	provs := provisionSteps(steps, job.RetryCount)
	for i, item := range ordered {
		sku, ok := byCode[item.SKUCode]
		if !ok {
			return s.failDriving(ctx, *job, plan, byCode, steps, fmt.Errorf("%w: %s", ErrNotFound, item.SKUCode), true)
		}
		if item.ResourceType == "" {
			item.ResourceType = sku.ResourceType
		}
		if i >= len(provs) {
			return s.startProvision(ctx, *job, item, sku, steps)
		}
		step := provs[i]
		switch step.Status {
		case StepSucceeded:
			continue
		case StepFailed:
			return errAgentHold
		default:
			return s.pollProvision(ctx, *job, item, sku, step)
		}
	}
	if !stepDone(steps, job.RetryCount, StepKindBind, "") {
		return s.finishBind(ctx, *job, steps)
	}
	if !stepDone(steps, job.RetryCount, StepKindSettle, "") {
		return s.finishSettle(ctx, *job, plan, steps)
	}
	return s.finishActive(ctx, *job)
}

func (s *Service) runLocalStep(ctx context.Context, job Job, steps []Step, kind, resourceType, skuCode, name string, fn func() error) error {
	id, err := s.stepID(ctx, job, steps, kind, resourceType, skuCode, name)
	if err != nil {
		return err
	}
	if err := fn(); err != nil {
		cause := s.abortStep(ctx, id, err)
		return s.failDriving(ctx, job, nil, nil, steps, cause, true)
	}
	if err := s.closeStep(ctx, id, StepSucceeded, nil); err != nil {
		return err
	}
	return errAgentSpin
}

func (s *Service) ensureCluster(ctx context.Context, job *Job, plan []PlanItem, byCode map[string]SKU, steps []Step) error {
	id, err := s.stepID(ctx, *job, steps, StepKindCluster, "", "", "选择集群")
	if err != nil {
		return err
	}
	cluster, err := s.planCluster(ctx, plan)
	if err != nil {
		return s.failDriving(ctx, *job, plan, byCode, steps, s.abortStep(ctx, id, err), true)
	}
	anchored, found, err := s.Store.OrderAnchorCluster(ctx, job.OrderID)
	if err != nil {
		return s.failDriving(ctx, *job, plan, byCode, steps, s.abortStep(ctx, id, err), true)
	}
	if found {
		cluster, err = pinAnchorCluster(cluster, anchored, true)
		if err != nil {
			return s.failDriving(ctx, *job, plan, byCode, steps, s.abortStep(ctx, id, err), true)
		}
	}
	cluster, err = s.selectCluster(ctx, plan, byCode, cluster)
	if err != nil {
		if found && errors.Is(err, ErrNoJointCluster) {
			err = ErrAnchorShort
		}
		return s.failDriving(ctx, *job, plan, byCode, steps, s.abortStep(ctx, id, err), true)
	}
	if cluster != "" && job.ClusterRef != cluster {
		job.ClusterRef = cluster
		if err := s.Store.UpdateJob(ctx, *job); err != nil {
			return s.failDriving(ctx, *job, plan, byCode, steps, s.abortStep(ctx, id, err), true)
		}
	}
	if err := s.closeStep(ctx, id, StepSucceeded, nil); err != nil {
		return err
	}
	return errAgentSpin
}

func (s *Service) startProvision(ctx context.Context, job Job, item PlanItem, sku SKU, steps []Step) error {
	name := stepLabel(sku.Name, item.Name)
	if name == "" {
		name = stepLabel(sku.SKUCode, item.SKUCode)
	}
	resType := sku.ResourceType
	if resType == "" {
		resType = item.ResourceType
	}
	code := sku.SKUCode
	if code == "" {
		code = item.SKUCode
	}
	stepID, err := s.openStep(ctx, job, StepKindProvision, resType, code, name)
	if err != nil {
		return err
	}
	if err := s.reserveStock(ctx, sku, item); err != nil {
		_ = s.abortStep(ctx, stepID, err)
		if len(provisionSteps(steps, job.RetryCount)) > 0 {
			return errAgentSpin
		}
		return s.failDriving(ctx, job, nil, nil, steps, err, true)
	}
	if resType != TypeCompute && resType != TypeStorage && resType != TypeNetwork {
		inst, undo, err := s.createOne(withProvisionStep(ctx, stepID), job, item, sku)
		if err != nil {
			if undo != nil {
				_ = undo()
			}
			_ = s.abortStep(ctx, stepID, err)
			return errAgentSpin
		}
		_ = inst
		if err := s.closeStep(ctx, stepID, StepSucceeded, nil); err != nil {
			return err
		}
		return errAgentSpin
	}
	return s.pollProvision(ctx, job, item, sku, Step{ID: stepID, Status: StepRunning, ResourceType: resType, SKUCode: code})
}

func (s *Service) pollProvision(ctx context.Context, job Job, item PlanItem, sku SKU, step Step) error {
	spec := ParseSpec(item.SpecJSON)
	if len(item.SpecJSON) == 0 {
		spec = ParseSpec(sku.SpecJSON)
	}
	qty := 1
	if item.Quantity.GreaterThan(decimal.NewFromInt(1)) {
		qty = int(item.Quantity.IntPart())
	}
	ctx = withProvisionStep(ctx, step.ID)
	id, out, err := s.agentProvision(ctx, job, sku, spec, qty)
	if errors.Is(err, errAgentHold) {
		return errAgentHold
	}
	if err == nil {
		var placed struct {
			PoolID int64 `json:"pool_id"`
		}
		_ = json.Unmarshal(out, &placed)
		if perr := s.verifyPlacement(ctx, inventory.ClusterFrom(ctx), placed.PoolID); perr != nil {
			return s.abandonProvision(ctx, job, item, sku, step, id, perr)
		}
		if err := s.recordAgentInstance(ctx, job, item, sku, id, out); err != nil {
			return err
		}
		if err := s.closeStep(ctx, step.ID, StepSucceeded, nil); err != nil {
			return err
		}
		return errAgentSpin
	}
	if id == "" {
		_ = s.abortStep(ctx, step.ID, err)
		return errAgentSpin
	}
	return s.abandonProvision(ctx, job, item, sku, step, id, err)
}

func (s *Service) abandonProvision(ctx context.Context, job Job, item PlanItem, sku SKU, step Step, instanceID string, cause error) error {
	cluster := inventory.ClusterFrom(ctx)
	if cluster == "" {
		cluster = job.ClusterRef
	}
	kind, err := releaseKind(sku.ResourceType)
	if err != nil {
		_ = s.abortStep(ctx, step.ID, cause)
		return errAgentSpin
	}
	raw, err := releaseTaskParams(instanceID, job.TenantID)
	if err != nil {
		return err
	}
	now, deadline, lease := s.taskWindow()
	rel, rerr := s.Tasks.ReleaseIfAbandoned(ctx, provisionTaskID(job.ProvisioningID, step.ID), clustertask.EnqueueRequest{
		TaskID:     clustertask.ReleaseTaskID(instanceID),
		ClusterRef: cluster,
		Kind:       kind,
		Params:     raw,
		Lease:      lease,
		DeadlineAt: deadline,
		Now:        now,
	})
	if errors.Is(rerr, clustertask.ErrAdopted) {
		return s.acceptLateProvision(ctx, job, item, sku, step, instanceID, cluster)
	}
	if rerr != nil && !errors.Is(rerr, clustertask.ErrNotReady) {
		return rerr
	}
	_ = rel
	if step.Status != StepFailed {
		if err := s.abortStep(ctx, step.ID, cause); err != nil {
			return err
		}
	}
	return errAgentHold
}

func (s *Service) acceptLateProvision(ctx context.Context, job Job, item PlanItem, sku SKU, step Step, instanceID, cluster string) error {
	task, err := s.Tasks.Get(ctx, provisionTaskID(job.ProvisioningID, step.ID))
	if err != nil {
		return err
	}
	if task.Status != clustertask.StatusSucceeded {
		return errAgentHold
	}
	out := agentSpec(cluster, instanceID, task.Result)
	if item.SKUCode == "" {
		item.SKUCode = sku.SKUCode
	}
	if err := s.recordAgentInstance(ctx, job, item, sku, instanceID, out); err != nil {
		return err
	}
	if err := s.closeStep(ctx, step.ID, StepSucceeded, nil); err != nil {
		return err
	}
	return errAgentSpin
}

func (s *Service) continueRollback(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU, steps []Step, failed *Step) error {
	if failed.CompensateStatus == StepCompensateOK {
		return s.releaseEarlier(ctx, job, plan, byCode, steps, failed.ID, nil)
	}
	sku := byCode[failed.SKUCode]
	instanceID := agentInstanceID(failed.ResourceType, provisionTaskID(job.ProvisioningID, failed.ID))
	cluster := job.ClusterRef
	task, err := s.Tasks.Get(ctx, provisionTaskID(job.ProvisioningID, failed.ID))
	if errors.Is(err, clustertask.ErrNotFound) {
		s.noteCompensation(ctx, failed.ID, nil)
		return s.releaseEarlier(ctx, job, plan, byCode, steps, failed.ID, nil)
	}
	if err != nil {
		return err
	}
	if task.Status == clustertask.StatusSucceeded {
		return s.acceptLateProvision(ctx, job, itemFor(plan, failed.SKUCode), sku, *failed, instanceID, cluster)
	}
	if task.Error == clustertask.LateSuccessParked {
		adopted, aerr := s.Tasks.AdoptParked(ctx, task.TaskID, s.now())
		if errors.Is(aerr, clustertask.ErrHeld) || errors.Is(aerr, clustertask.ErrNotReady) {
			return errAgentHold
		}
		if aerr != nil && !errors.Is(aerr, clustertask.ErrClosed) {
			return aerr
		}
		if aerr == nil && adopted.Status == clustertask.StatusSucceeded {
			return s.acceptLateProvision(ctx, job, itemFor(plan, failed.SKUCode), sku, *failed, instanceID, cluster)
		}
	}
	rel, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(instanceID))
	if errors.Is(err, clustertask.ErrNotFound) {
		return s.abandonProvision(ctx, job, itemFor(plan, failed.SKUCode), sku, *failed, instanceID, errors.New(failed.ErrorMessage))
	}
	if err != nil {
		return err
	}
	switch rel.Status {
	case clustertask.StatusPending, clustertask.StatusClaimed:
		return errAgentHold
	case clustertask.StatusCancelled:
		return s.acceptLateProvision(ctx, job, itemFor(plan, failed.SKUCode), sku, *failed, instanceID, cluster)
	case clustertask.StatusSucceeded:
		s.noteCompensation(ctx, failed.ID, nil)
		_ = s.markInstanceFailed(ctx, instanceID)
		return s.releaseEarlier(ctx, job, plan, byCode, steps, failed.ID, nil)
	default:
		cause := fmt.Errorf("%w: 集群任务超时，没有收到代理回写", ErrInventory)
		if rel.Error != "" {
			cause = fmt.Errorf("%w: 代理执行失败：%s", ErrInventory, rel.Error)
		}
		s.noteCompensation(ctx, failed.ID, cause)
		return s.failDriving(ctx, job, plan, byCode, steps, cause, false)
	}
}

func (s *Service) releaseEarlier(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU, steps []Step, skip int64, reason error) error {
	provs := provisionSteps(steps, job.RetryCount)
	for i := len(provs) - 1; i >= 0; i-- {
		step := provs[i]
		if step.ID == skip || step.Status != StepSucceeded {
			continue
		}
		if step.CompensateStatus == StepCompensateOK {
			continue
		}
		if step.CompensateStatus == StepCompensateFailed {
			return s.failDriving(ctx, job, plan, byCode, steps, errors.New(step.CompensateError), false)
		}
		instanceID := agentInstanceID(step.ResourceType, provisionTaskID(job.ProvisioningID, step.ID))
		kind, err := releaseKind(step.ResourceType)
		if err != nil {
			s.noteCompensation(ctx, step.ID, err)
			return s.failDriving(ctx, job, plan, byCode, steps, err, false)
		}
		raw, err := releaseTaskParams(instanceID, job.TenantID)
		if err != nil {
			return err
		}
		now, deadline, lease := s.taskWindow()
		if _, err := s.Tasks.Enqueue(ctx, clustertask.EnqueueRequest{
			TaskID:     clustertask.ReleaseTaskID(instanceID),
			ClusterRef: job.ClusterRef,
			Kind:       kind,
			Params:     raw,
			Lease:      lease,
			DeadlineAt: deadline,
			Now:        now,
		}); err != nil {
			return err
		}
		rel, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(instanceID))
		if err != nil {
			return err
		}
		switch rel.Status {
		case clustertask.StatusPending, clustertask.StatusClaimed:
			return errAgentHold
		case clustertask.StatusSucceeded:
			s.noteCompensation(ctx, step.ID, nil)
			_ = s.markInstanceFailed(ctx, instanceID)
		default:
			cause := fmt.Errorf("%w: 集群任务超时，没有收到代理回写", ErrInventory)
			if rel.Status == clustertask.StatusFailed && rel.Error != "" {
				cause = fmt.Errorf("%w: 代理执行失败：%s", ErrInventory, rel.Error)
			}
			s.noteCompensation(ctx, step.ID, cause)
			return s.failDriving(ctx, job, plan, byCode, steps, cause, false)
		}
	}
	if reason == nil {
		reason = errors.New("集群任务超时，没有收到代理回写")
		for _, step := range provs {
			if step.Status == StepFailed && step.ErrorMessage != "" {
				reason = errors.New(step.ErrorMessage)
				break
			}
		}
	}
	return s.failDriving(ctx, job, plan, byCode, steps, reason, true)
}

func (s *Service) finishBind(ctx context.Context, job Job, steps []Step) error {
	id, err := s.stepID(ctx, job, steps, StepKindBind, "", "", "写入绑定")
	if err != nil {
		return err
	}
	maps, err := s.Store.ListMappings(ctx, true)
	if err != nil {
		return s.abortStep(ctx, id, err)
	}
	insts, err := s.Store.ListInstancesByProvisioning(ctx, job.ProvisioningID)
	if err != nil {
		return s.abortStep(ctx, id, err)
	}
	created := make([]Instance, 0, len(insts))
	for _, inst := range insts {
		if inst.Status == InstCreating || inst.Status == InstRunning {
			created = append(created, inst)
		}
	}
	if err := s.writeBindings(ctx, created, maps); err != nil {
		_ = s.abortStep(ctx, id, err)
		return s.releaseEarlier(ctx, job, nil, nil, steps, 0, err)
	}
	if err := s.closeStep(ctx, id, StepSucceeded, nil); err != nil {
		return err
	}
	return errAgentSpin
}

func (s *Service) finishSettle(ctx context.Context, job Job, plan []PlanItem, steps []Step) error {
	id, err := s.stepID(ctx, job, steps, StepKindSettle, "", "", "结算预付")
	if err != nil {
		return err
	}
	if err := s.settlePrepaid(ctx, job, plan); err != nil {
		_ = s.abortStep(ctx, id, err)
		return s.releaseEarlier(ctx, job, plan, nil, steps, 0, err)
	}
	if err := s.closeStep(ctx, id, StepSucceeded, nil); err != nil {
		return err
	}
	return errAgentSpin
}

func (s *Service) finishActive(ctx context.Context, job Job) error {
	job.Status = JobActive
	job.FinishedAt = s.now()
	job.HasFinished = true
	job.RollbackReason = ""
	if err := s.Store.UpdateJob(ctx, job); err != nil {
		return err
	}
	if s.Orders != nil {
		if err := s.Orders.CompleteOrder(ctx, job.OrderID); err != nil {
			log.Printf("provision complete order %s: %v", job.OrderID, err)
		}
	} else if s.Store != nil && s.Store.DB != nil {
		_, _ = s.Store.DB.ExecContext(ctx, `
			UPDATE `+"`order`"+` SET status = 'completed', completed_at = ?
			WHERE order_no = ? AND status = 'paid'`, s.now(), job.OrderID)
	}
	return nil
}

func (s *Service) failDriving(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU, steps []Step, reason error, restore bool) error {
	if reason == nil {
		reason = errors.New("开通失败")
	}
	held := make([]heldStock, 0)
	for _, item := range plan {
		var sku SKU
		if byCode != nil {
			sku = byCode[item.SKUCode]
		}
		held = append(held, heldStock{sku: sku, item: item})
	}
	_ = steps
	job.Status = statusAfterUndo(nil)
	if !restore {
		job.Status = JobPartial
	}
	job.RollbackReason = stepErrText(reason)
	job.FinishedAt = s.now()
	job.HasFinished = true
	if err := s.saveFailedJob(ctx, job, held, restore); err != nil {
		return err
	}
	s.emitFailed(ctx, job)
	return reason
}

func (s *Service) recordAgentInstance(ctx context.Context, job Job, item PlanItem, sku SKU, id string, spec json.RawMessage) error {
	if id == "" {
		return fmt.Errorf("%w: 没有实例编号", ErrInvalid)
	}
	if _, err := s.Store.GetInstance(ctx, id); err == nil {
		return nil
	}
	orderItem := item.OrderItemID
	inst := Instance{
		InstanceID:     id,
		ProvisioningID: job.ProvisioningID,
		OrderItemID:    orderItem,
		TenantID:       job.TenantID,
		SKUCode:        sku.SKUCode,
		SKUName:        sku.Name,
		ResourceType:   sku.ResourceType,
		SpecJSON:       spec,
		Status:         InstCreating,
	}
	if err := s.Store.InsertInstance(ctx, s.Store.DB, inst); err != nil {
		if isDup(err) {
			return nil
		}
		return err
	}
	return nil
}

func (s *Service) markInstanceFailed(ctx context.Context, id string) error {
	if _, err := s.Store.GetInstance(ctx, id); err != nil {
		return nil
	}
	return s.Store.SetInstanceStatus(ctx, s.Store.DB, id, InstFailed, nil, nil)
}

func (s *Service) stepID(ctx context.Context, job Job, steps []Step, kind, resourceType, skuCode, name string) (int64, error) {
	if st := openStepOf(steps, job.RetryCount, kind, skuCode); st != nil {
		return st.ID, nil
	}
	return s.openStep(ctx, job, kind, resourceType, skuCode, name)
}

func itemFor(plan []PlanItem, skuCode string) PlanItem {
	for _, item := range plan {
		if item.SKUCode == skuCode {
			return item
		}
	}
	return PlanItem{SKUCode: skuCode}
}

func stepDone(steps []Step, attempt int, kind, skuCode string) bool {
	for _, st := range steps {
		if st.Attempt == attempt && st.Kind == kind && st.Status == StepSucceeded && (skuCode == "" || st.SKUCode == skuCode) {
			return true
		}
	}
	return false
}

func openStepOf(steps []Step, attempt int, kind, skuCode string) *Step {
	var found *Step
	for i := range steps {
		st := &steps[i]
		if st.Attempt != attempt || st.Kind != kind || st.Status != StepRunning {
			continue
		}
		if skuCode != "" && st.SKUCode != skuCode {
			continue
		}
		found = st
	}
	return found
}

func provisionSteps(steps []Step, attempt int) []Step {
	out := make([]Step, 0)
	for _, st := range steps {
		if st.Attempt == attempt && st.Kind == StepKindProvision {
			out = append(out, st)
		}
	}
	return out
}

func failedProvision(steps []Step, attempt int) *Step {
	provs := provisionSteps(steps, attempt)
	for i := len(provs) - 1; i >= 0; i-- {
		if provs[i].Status == StepFailed {
			return &provs[i]
		}
	}
	return nil
}
