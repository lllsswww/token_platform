package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"

	"token_system/internal/compute"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type PaidOrder struct {
	OrderNo  string
	TenantID int64
	Items    []PlanItem
}

func (s *Service) HandleOrderPaid(ctx context.Context, order PaidOrder) error {
	if s == nil || s.Store == nil {
		return nil
	}
	if !hasProvisionable(order.Items) {
		return nil
	}
	return s.RunProvisioning(ctx, order)
}

func hasProvisionable(items []PlanItem) bool {
	for _, it := range items {
		code := strings.TrimSpace(it.SKUCode)
		if code == "" || strings.EqualFold(code, "BALANCE") {
			continue
		}
		return true
	}
	return false
}

func (s *Service) RunProvisioning(ctx context.Context, order PaidOrder) error {
	if strings.TrimSpace(order.OrderNo) == "" || order.TenantID <= 0 {
		return fmt.Errorf("%w: order_no and tenant_id required", ErrInvalid)
	}
	existing, err := s.Store.GetJobByOrder(ctx, order.OrderNo)
	if err == nil {
		switch existing.Status {
		case JobActive:
			return nil
		case JobProvisioning:
			return nil
		}
		return s.retryLocked(ctx, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) && !isNoRows(err) {
		return err
	}

	skus, err := s.Store.ListSKUs(ctx, "", "")
	if err != nil {
		return err
	}
	maps, err := s.Store.ListMappings(ctx, true)
	if err != nil {
		return err
	}
	plan := ExpandMustBind(order.Items, skus, maps)
	if err := ValidateBinding(plan, maps); err != nil {
		return err
	}
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	for i := range plan {
		sku, ok := byCode[plan[i].SKUCode]
		if !ok {
			return fmt.Errorf("%w: %s", ErrNotFound, plan[i].SKUCode)
		}
		if sku.Status == StatusOffSale {
			return fmt.Errorf("%w: %s", ErrOffShelf, sku.SKUCode)
		}
		plan[i].SKUID = sku.ID
		plan[i].Name = sku.Name
		plan[i].ResourceType = sku.ResourceType
		plan[i].BillingMode = sku.BillingMode
		plan[i].SpecJSON = sku.SpecJSON
		if plan[i].Quantity.IsZero() {
			plan[i].Quantity = decimal.NewFromInt(1)
		}
		plan[i].QuantityStr = plan[i].Quantity.String()
	}
	raw, _ := json.Marshal(plan)
	job := Job{
		ProvisioningID: "PRV" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16],
		OrderID:        order.OrderNo,
		TenantID:       order.TenantID,
		PlanJSON:       raw,
		Status:         JobPending,
	}
	if err := s.Store.InsertJob(ctx, job); err != nil {
		if isDup(err) {
			cur, getErr := s.Store.GetJobByOrder(ctx, order.OrderNo)
			if getErr != nil {
				return getErr
			}
			return s.retryLocked(ctx, cur)
		}
		return err
	}
	return s.execute(ctx, job, plan, byCode)
}

func (s *Service) Retry(ctx context.Context, provisioningID string) (Job, error) {
	job, err := s.Store.GetJob(ctx, provisioningID)
	if err != nil {
		return Job{}, err
	}
	if job.Status == JobActive {
		return job, nil
	}
	if job.Status != JobFailed && job.Status != JobRolledBack && job.Status != JobPending {
		return Job{}, fmt.Errorf("%w: status=%s", ErrJobStatus, job.Status)
	}
	if err := s.retryLocked(ctx, job); err != nil {
		return Job{}, err
	}
	return s.Store.GetJob(ctx, provisioningID)
}

func (s *Service) retryLocked(ctx context.Context, job Job) error {
	if job.Status == JobActive || job.Status == JobProvisioning {
		return nil
	}
	var plan []PlanItem
	_ = json.Unmarshal(job.PlanJSON, &plan)
	skus, err := s.Store.ListSKUs(ctx, "", "")
	if err != nil {
		return err
	}
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	job.RetryCount++
	job.RollbackReason = ""
	job.HasFinished = false
	return s.execute(ctx, job, plan, byCode)
}

type sagaStep struct {
	name string
	run  func() error
	undo func() error
}

func (s *Service) execute(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU) error {
	now := s.now()
	job.Status = JobProvisioning
	job.StartedAt = now
	job.HasStarted = true
	if err := s.Store.UpdateJob(ctx, job); err != nil {
		return err
	}

	created := make([]Instance, 0, len(plan))
	undos := make([]func() error, 0)
	fail := func(err error) error {
		reason := err.Error()
		for i := len(undos) - 1; i >= 0; i-- {
			if uerr := undos[i](); uerr != nil {
				log.Printf("provision compensate %s: %v", job.ProvisioningID, uerr)
			}
		}
		job.Status = JobRolledBack
		job.RollbackReason = reason
		job.FinishedAt = s.now()
		job.HasFinished = true
		_ = s.Store.UpdateJob(ctx, job)
		return err
	}

	maps, _ := s.Store.ListMappings(ctx, true)
	if err := ValidateBinding(plan, maps); err != nil {
		return fail(err)
	}

	for i := range plan {
		item := plan[i]
		sku := byCode[item.SKUCode]
		if err := s.reserveStock(ctx, sku, item); err != nil {
			return fail(err)
		}
		skuCopy := sku
		undos = append(undos, func() error {
			return s.releaseStock(ctx, skuCopy, item)
		})

		inst, undo, err := s.createOne(ctx, job, item, sku)
		if err != nil {
			return fail(err)
		}
		created = append(created, inst)
		if undo != nil {
			undos = append(undos, undo)
		}
	}

	idBySKU := map[string]string{}
	for _, inst := range created {
		idBySKU[inst.SKUCode] = inst.InstanceID
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return fail(err)
	}
	for _, inst := range created {
		bound := boundIDs(inst.SKUCode, idBySKU, maps)
		_ = s.Store.SetInstanceStatus(ctx, tx, inst.InstanceID, InstRunning, bound, nil)
		for _, bid := range bound {
			rel := relationOf(inst.SKUCode, skuCodeOf(bid, created), maps)
			if err := s.Store.InsertBinding(ctx, tx, Binding{
				InstanceID:     inst.InstanceID,
				BindType:       rel,
				BindInstanceID: bid,
				BindRule:       "config",
				Status:         "active",
			}); err != nil && !isDup(err) {
				_ = tx.Rollback()
				return fail(err)
			}
		}
		if inst.OrderItemID > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE order_item SET resource_instance_id = ? WHERE id = ?`, inst.InstanceID, inst.OrderItemID); err != nil {
				_ = tx.Rollback()
				return fail(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if s.Billing != nil {
		for _, inst := range created {
			sku := byCode[inst.SKUCode]
			if err := s.chargeSubscription(ctx, job.TenantID, sku, inst); err != nil {
				return fail(err)
			}
		}
	}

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
	} else {
		_, _ = s.Store.DB.ExecContext(ctx, `
			UPDATE `+"`order`"+` SET status = 'completed', completed_at = ?
			WHERE order_no = ? AND status = 'paid'`, s.now(), job.OrderID)
	}
	return nil
}

func (s *Service) createOne(ctx context.Context, job Job, item PlanItem, sku SKU) (Instance, func() error, error) {
	spec := ParseSpec(item.SpecJSON)
	if len(item.SpecJSON) == 0 {
		spec = ParseSpec(sku.SpecJSON)
	}
	qty := 1
	if item.Quantity.GreaterThan(decimal.NewFromInt(1)) {
		qty = int(item.Quantity.IntPart())
	}
	var (
		id   string
		out  json.RawMessage
		err  error
		undo func() error
	)
	switch sku.ResourceType {
	case TypeCompute:
		if s.Compute == nil {
			return Instance{}, nil, fmt.Errorf("%w: compute allocator missing", ErrInventory)
		}
		model := spec.Model
		if model == "" {
			model = spec.PublicModel
		}
		if model == "" {
			model = sku.SKUCode
		}
		gpu := spec.GPUCount
		if gpu <= 0 {
			gpu = qty
		}
		id, out, err = s.Compute.Allocate(ctx, model, compute.Hints{
			PoolID:   spec.PoolID,
			GPUCount: gpu,
			GPUType:  spec.GPUType,
		})
		if err != nil {
			if errors.Is(err, compute.ErrCapacity) || strings.Contains(strings.ToLower(err.Error()), "insufficient") {
				return Instance{}, nil, fmt.Errorf("%w: %v", ErrInventory, err)
			}
			return Instance{}, nil, err
		}
		cid := id
		undo = func() error { return s.Compute.Release(context.Background(), cid) }
	case TypeStorage:
		prov := s.Storage
		if prov == nil {
			prov = FakeStorage{}
		}
		id, out, err = prov.Provision(ctx, job.TenantID, sku, spec)
		if err != nil {
			return Instance{}, nil, err
		}
		sid := id
		undo = func() error { return prov.Release(context.Background(), sid) }
	case TypeNetwork:
		prov := s.Network
		if prov == nil {
			prov = FakeNetwork{}
		}
		id, out, err = prov.Provision(ctx, job.TenantID, sku, spec)
		if err != nil {
			return Instance{}, nil, err
		}
		nid := id
		undo = func() error { return prov.Release(context.Background(), nid) }
	case TypeToken:
		id = "tok-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
		out = sku.SpecJSON
	default:
		return Instance{}, nil, fmt.Errorf("%w: unknown resource_type %s", ErrInvalid, sku.ResourceType)
	}
	inst := Instance{
		InstanceID:     id,
		ProvisioningID: job.ProvisioningID,
		OrderItemID:    item.OrderItemID,
		TenantID:       job.TenantID,
		SKUCode:        sku.SKUCode,
		SKUName:        sku.Name,
		ResourceType:   sku.ResourceType,
		SpecJSON:       out,
		Status:         InstCreating,
	}
	if err := s.Store.InsertInstance(ctx, s.Store.DB, inst); err != nil {
		if undo != nil {
			_ = undo()
		}
		return Instance{}, nil, err
	}
	return inst, func() error {
		_ = s.Store.SetInstanceStatus(ctx, s.Store.DB, inst.InstanceID, InstFailed, nil, nil)
		if undo != nil {
			return undo()
		}
		return nil
	}, nil
}

func (s *Service) reserveStock(ctx context.Context, sku SKU, item PlanItem) error {
	if sku.ResourceType == TypeCompute {
		return nil
	}
	spec := ParseSpec(sku.SpecJSON)
	if spec.Stock == nil {
		return nil
	}
	need := 1
	if item.Quantity.GreaterThan(decimal.NewFromInt(1)) {
		need = int(item.Quantity.IntPart())
	}
	if *spec.Stock < need {
		return fmt.Errorf("%w: %s stock=%d need=%d", ErrInventory, sku.SKUCode, *spec.Stock, need)
	}
	left := *spec.Stock - need
	spec.Stock = &left
	raw, _ := json.Marshal(spec)
	_, err := s.Store.DB.ExecContext(ctx, `UPDATE resource_sku SET spec_json = ? WHERE id = ?`, raw, sku.ID)
	return err
}

func (s *Service) releaseStock(ctx context.Context, sku SKU, item PlanItem) error {
	cur, err := s.Store.GetSKU(ctx, sku.ID)
	if err != nil {
		return err
	}
	spec := ParseSpec(cur.SpecJSON)
	if spec.Stock == nil {
		return nil
	}
	need := 1
	if item.Quantity.GreaterThan(decimal.NewFromInt(1)) {
		need = int(item.Quantity.IntPart())
	}
	left := *spec.Stock + need
	spec.Stock = &left
	raw, _ := json.Marshal(spec)
	_, err = s.Store.DB.ExecContext(ctx, `UPDATE resource_sku SET spec_json = ? WHERE id = ?`, raw, sku.ID)
	return err
}

func (s *Service) chargeSubscription(ctx context.Context, tenantID int64, sku SKU, inst Instance) error {
	if sku.BillingMode != BillSubscription {
		return nil
	}
	price, err := s.Store.EffectivePriceBySKU(ctx, sku.SKUCode, s.now())
	if err != nil || !price.HasPublished {
		return nil
	}
	amt := CheckoutUnit(sku.BillingMode, price)
	if amt.LessThanOrEqual(decimal.Zero) {
		return nil
	}
	kind := sku.ResourceType
	return s.Billing.DirectCharge(ctx, DirectChargeReq{
		TenantID:     tenantID,
		RequestID:    kind + ":" + inst.InstanceID + ":setup",
		SKUCode:      sku.SKUCode,
		Kind:         kind,
		Amount:       amt,
		PriceVersion: price.Version,
		Strict:       true,
	})
}

func boundIDs(srcCode string, idBySKU map[string]string, maps []Mapping) []string {
	out := make([]string, 0)
	for _, m := range maps {
		if !m.Enabled || m.SourceCode != srcCode {
			continue
		}
		if id, ok := idBySKU[m.TargetCode]; ok {
			out = append(out, id)
		}
	}
	return out
}

func relationOf(src, dst string, maps []Mapping) string {
	for _, m := range maps {
		if m.SourceCode == src && m.TargetCode == dst {
			return m.RelationType
		}
	}
	return RelMustBind
}

func skuCodeOf(instanceID string, created []Instance) string {
	for _, inst := range created {
		if inst.InstanceID == instanceID {
			return inst.SKUCode
		}
	}
	return ""
}

func isNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}

func isDup(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
}
