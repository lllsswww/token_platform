package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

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
	for _, p := range pending {
		if err := s.releaseProvider(ctx, p); err != nil {
			return Instance{}, err
		}
	}

	var plan []PlanItem
	if job, err := s.Store.GetJob(ctx, inst.ProvisioningID); err == nil {
		_ = json.Unmarshal(job.PlanJSON, &plan)
	}

	now := s.now()
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return Instance{}, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range pending {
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

func (s *Service) releaseProvider(ctx context.Context, inst Instance) error {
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
