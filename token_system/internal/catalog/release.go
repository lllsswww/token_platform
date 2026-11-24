package catalog

import (
	"context"
	"errors"
	"strings"

	"token_system/internal/clustertask"
	"token_system/internal/compute"
)

// ReleaseInstance stops a provisioned resource and its same-job companions.
// GPU cards return to the compute pool. Orders are not refunded.
func (s *Service) ReleaseInstance(ctx context.Context, instanceID string) (Instance, error) {
	if s == nil || s.Store == nil {
		return Instance{}, ErrInvalid
	}
	instanceID = strings.TrimSpace(instanceID)
	if instanceID == "" {
		return Instance{}, ErrNotFound
	}
	inst, err := s.Store.GetInstance(ctx, instanceID)
	if err != nil {
		return Instance{}, err
	}
	if inst.Status == InstReleased {
		return inst, nil
	}

	peers, err := s.Store.ListInstancesByProvisioning(ctx, inst.ProvisioningID)
	if err != nil {
		return Instance{}, err
	}
	if len(peers) == 0 {
		peers = []Instance{inst}
	}

	pending := make([]Instance, 0, len(peers))
	for _, p := range peers {
		if p.Status == InstReleased {
			continue
		}
		pending = append(pending, p)
	}
	job, jerr := s.Store.GetJob(ctx, inst.ProvisioningID)
	// An active order released through the console must not sit inside this
	// request until the agent writes back. The driver marks the rows released
	// after the delete succeeds. Other jobs still wait, so force-release and
	// compensation keep their "mark only after the provider returns" rule.
	if s.agentOn() && jerr == nil && job.Status == JobActive && needsAgentRelease(pending) {
		return s.releaseInstanceQueued(ctx, inst)
	}
	return s.releaseInstanceNow(ctx, inst, pending)
}

func (s *Service) releaseInstanceNow(ctx context.Context, inst Instance, pending []Instance) (Instance, error) {
	for _, p := range pending {
		if err := s.releaseProvider(ctx, p); err != nil {
			return Instance{}, err
		}
	}
	return s.commitRelease(ctx, inst.InstanceID, pending)
}

func (s *Service) releaseInstanceQueued(ctx context.Context, inst Instance) (Instance, error) {
	ctx = context.WithoutCancel(ctx)
	err := s.withProvisionLock(ctx, inst.ProvisioningID, func(ctx context.Context) error {
		fresh, err := s.Store.ListInstancesByProvisioning(ctx, inst.ProvisioningID)
		if err != nil {
			return err
		}
		pending := make([]Instance, 0, len(fresh))
		for _, p := range fresh {
			if p.Status != InstReleased {
				pending = append(pending, p)
			}
		}
		for _, p := range pending {
			if !agentReleaseType(p.ResourceType) {
				continue
			}
			if _, err := s.enqueueAgentRelease(ctx, s.instanceCluster(ctx, p), p.ResourceType, p.InstanceID, p.TenantID); err != nil {
				return err
			}
		}
		if !s.releasesSucceeded(ctx, pending) {
			return nil
		}
		_, err = s.commitRelease(ctx, inst.InstanceID, pending)
		return err
	})
	if err != nil {
		return Instance{}, err
	}
	return s.Store.GetInstance(ctx, inst.InstanceID)
}

func (s *Service) commitRelease(ctx context.Context, instanceID string, pending []Instance) (Instance, error) {
	if len(pending) == 0 {
		return s.Store.GetInstance(ctx, instanceID)
	}
	var plan []PlanItem
	provID := pending[0].ProvisioningID
	if job, err := s.Store.GetJob(ctx, provID); err == nil {
		plan = hydratedPlan(job.PlanJSON)
	}
	now := s.now()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Instance{}, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range pending {
		cur, err := s.Store.GetInstance(ctx, p.InstanceID)
		if err != nil {
			return Instance{}, err
		}
		if cur.Status == InstReleased {
			continue
		}
		if err := s.Store.SetInstanceStatus(ctx, tx, p.InstanceID, InstReleased, p.BoundInstanceIDs, &now); err != nil {
			return Instance{}, err
		}
		if err := s.Store.DeactivateBindings(ctx, tx, p.InstanceID); err != nil {
			return Instance{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Instance{}, err
	}
	for _, p := range pending {
		sku, skuErr := s.Store.GetSKUByCode(ctx, p.SKUCode)
		if skuErr != nil {
			continue
		}
		_ = s.releaseStock(ctx, sku, PlanItem{Quantity: reservedQty(plan, p)})
	}
	return s.Store.GetInstance(ctx, instanceID)
}

func needsAgentRelease(pending []Instance) bool {
	for _, p := range pending {
		if agentReleaseType(p.ResourceType) {
			return true
		}
	}
	return false
}

func agentReleaseType(resourceType string) bool {
	switch resourceType {
	case TypeCompute, TypeStorage, TypeNetwork:
		return true
	default:
		return false
	}
}

func (s *Service) instanceCluster(ctx context.Context, inst Instance) string {
	cluster := ParseSpec(inst.SpecJSON).ClusterRef
	if cluster == "" && s.Store != nil {
		if job, err := s.Store.GetJob(ctx, inst.ProvisioningID); err == nil {
			cluster = job.ClusterRef
		}
	}
	return cluster
}

func (s *Service) releasesSucceeded(ctx context.Context, pending []Instance) bool {
	saw := false
	for _, p := range pending {
		if !agentReleaseType(p.ResourceType) {
			continue
		}
		saw = true
		task, err := s.Tasks.Get(ctx, clustertask.ReleaseTaskID(p.InstanceID))
		if err != nil || task.Status != clustertask.StatusSucceeded {
			return false
		}
	}
	return saw || len(pending) == 0
}

func (s *Service) releaseProvider(ctx context.Context, inst Instance) error {
	if s.agentOn() {
		switch inst.ResourceType {
		case TypeCompute, TypeStorage, TypeNetwork:
			cluster := ParseSpec(inst.SpecJSON).ClusterRef
			if cluster == "" && s.Store != nil {
				if job, err := s.Store.GetJob(ctx, inst.ProvisioningID); err == nil {
					cluster = job.ClusterRef
				}
			}
			return s.agentRelease(ctx, cluster, inst.ResourceType, inst.InstanceID, inst.TenantID)
		}
	}
	switch inst.ResourceType {
	case TypeCompute:
		if s.Compute == nil {
			return fmtRelease("compute allocator missing")
		}
		err := s.Compute.Release(ctx, inst.InstanceID)
		if isBenignReleaseErr(err) {
			return nil
		}
		return err
	case TypeStorage:
		prov := s.Storage
		if prov == nil {
			prov = FakeStorage{}
		}
		return ignoreBenign(prov.Release(ctx, inst.InstanceID))
	case TypeNetwork:
		prov := s.Network
		if prov == nil {
			prov = FakeNetwork{}
		}
		return ignoreBenign(prov.Release(ctx, inst.InstanceID))
	case TypeToken:
		return nil
	default:
		return fmtRelease("unknown resource_type " + inst.ResourceType)
	}
}

func fmtRelease(msg string) error {
	return errors.New(msg)
}

func ignoreBenign(err error) error {
	if isBenignReleaseErr(err) {
		return nil
	}
	return err
}

func isBenignReleaseErr(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, compute.ErrAlreadyReleased) || errors.Is(err, compute.ErrInstanceNotFound) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already released") || strings.Contains(msg, "instance not found")
}
