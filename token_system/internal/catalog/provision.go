package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"token_system/internal/compute"
	"token_system/internal/inventory"
	"token_system/internal/notify"
	"token_system/internal/redact"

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
		if isForceReleased(existing) {
			// A redelivered "order paid" event must not hand the resources back
			// that the platform has just taken away.
			log.Printf("provision %s: order %s was force-released by the platform, not provisioning again", existing.ProvisioningID, order.OrderNo)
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
		plan[i].SKUID = sku.ID
		plan[i].Name = sku.Name
		plan[i].ResourceType = sku.ResourceType
		plan[i].BillingMode = sku.BillingMode
		plan[i].SpecJSON = sku.SpecJSON
		if plan[i].Quantity.IsZero() {
			plan[i].Quantity = decimal.NewFromInt(1)
		}
		plan[i].QuantityStr = plan[i].Quantity.String()
		if plan[i].Amount.GreaterThan(decimal.Zero) {
			plan[i].AmountStr = plan[i].Amount.StringFixed(8)
		}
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
	if job.Status != JobFailed && job.Status != JobRolledBack && job.Status != JobPending && job.Status != JobPartial {
		return Job{}, fmt.Errorf("%w: status=%s", ErrJobStatus, job.Status)
	}
	if isForceReleased(job) {
		return Job{}, fmt.Errorf("%w: 该任务的资源已被平台强制释放，不能再重试；如需重新开通，请客户重新下单", ErrForceReleased)
	}
	if err := s.retryLocked(ctx, job); err != nil {
		return Job{}, err
	}
	return s.Store.GetJob(ctx, provisioningID)
}

// hydratedPlan reads a stored plan and rebuilds the decimal quantity that the
// JSON does not carry (PlanItem.Quantity is json:"-"; QuantityStr is stored).
// Every path that works from a saved plan (retry, release, force release) must
// go through it, or a multi-unit order would reserve and give back 1 unit.
func hydratedPlan(raw json.RawMessage) []PlanItem {
	var plan []PlanItem
	_ = json.Unmarshal(raw, &plan)
	for i := range plan {
		if d, err := decimal.NewFromString(strings.TrimSpace(plan[i].QuantityStr)); err == nil && d.GreaterThan(decimal.Zero) {
			plan[i].Quantity = d
		} else {
			plan[i].Quantity = decimal.NewFromInt(1)
		}
	}
	return plan
}

type provisionLockKey struct{}

func (s *Service) retryLocked(ctx context.Context, job Job) error {
	if ctx.Value(provisionLockKey{}) != job.ProvisioningID {
		return s.withProvisionLock(ctx, job.ProvisioningID, func(ctx context.Context) error {
			return s.retryLocked(ctx, job)
		})
	}
	if s != nil && s.Store != nil {
		cur, err := s.Store.GetJob(ctx, job.ProvisioningID)
		if err != nil {
			return err
		}
		job = cur
	}
	if job.Status == JobActive || job.Status == JobProvisioning {
		return nil
	}
	plan := hydratedPlan(job.PlanJSON)
	skus, err := s.Store.ListSKUs(ctx, "", "")
	if err != nil {
		return err
	}
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	if job.Status == JobPartial {
		saveCtx := context.WithoutCancel(ctx)
		if err := s.finishCompensation(saveCtx, job.ProvisioningID); err != nil {
			return err
		}
		if err := s.restorePartialStock(saveCtx, job, plan, byCode); err != nil {
			return err
		}
	}
	job.RetryCount++
	job.RollbackReason = ""
	job.HasFinished = false
	return s.execute(ctx, job, plan, byCode)
}

func (s *Service) withProvisionLock(ctx context.Context, id string, fn func(context.Context) error) error {
	ctx = context.WithValue(ctx, provisionLockKey{}, id)
	if s == nil || s.Store == nil || s.Store.DB == nil || strings.TrimSpace(id) == "" {
		return fn(ctx)
	}
	conn, err := s.Store.DB.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT GET_LOCK(?, 20)`, "prov:"+id).Scan(&got); err != nil {
		return err
	}
	if got.Int64 != 1 {
		return fmt.Errorf("%w: %w", ErrJobStatus, ErrProvisioningBusy)
	}
	defer conn.ExecContext(context.Background(), `SELECT RELEASE_LOCK(?)`, "prov:"+id)
	return fn(ctx)
}

func (s *Service) finishCompensation(ctx context.Context, provisioningID string) error {
	items, err := s.Store.ListInstancesByProvisioning(ctx, provisioningID)
	if err != nil {
		return err
	}
	for _, inst := range items {
		if !needsCompensate(inst.Status) {
			continue
		}
		if err := s.releaseProvider(ctx, inst); err != nil {
			return err
		}
		if err := s.Store.SetInstanceStatus(ctx, s.Store.DB, inst.InstanceID, InstFailed, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

func needsCompensate(status string) bool {
	switch status {
	case InstCompensate, InstCreating, InstRunning:
		return true
	default:
		return false
	}
}

type sagaStep struct {
	name string
	run  func() error
	undo func() error
}

func (s *Service) execute(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU) error {
	if ctx.Value(provisionLockKey{}) != job.ProvisioningID {
		return s.withProvisionLock(ctx, job.ProvisioningID, func(ctx context.Context) error {
			return s.execute(ctx, job, plan, byCode)
		})
	}
	fillPlanAmounts(plan)
	if s.agentOn() {
		err := s.advanceAgent(ctx, job, plan, byCode)
		if errors.Is(err, errAgentHold) {
			return nil
		}
		return err
	}
	now := s.now()
	job.Status = JobProvisioning
	job.StartedAt = now
	job.HasStarted = true
	if err := s.Store.UpdateJob(ctx, job); err != nil {
		return err
	}

	created := make([]Instance, 0, len(plan))
	undos := make([]stepUndo, 0)
	var held []heldStock
	fail := func(err error) error {
		// rollback_reason is VARCHAR(512); the part every audience may read comes
		// first, so a cut loses platform detail before it loses anything else.
		reason := redact.Truncate(err.Error(), 400)
		saveCtx := context.WithoutCancel(ctx)
		undoErr := applyStepUndos(saveCtx, s, undos)
		if undoErr != nil {
			log.Printf("provision compensate %s: %v", job.ProvisioningID, undoErr)
		}
		job.Status = statusAfterUndo(undoErr)
		job.RollbackReason = reason
		job.FinishedAt = s.now()
		job.HasFinished = true
		if saveErr := s.saveFailedJob(saveCtx, job, held, undoErr == nil); saveErr != nil {
			log.Printf("provision save %s: %v", job.ProvisioningID, saveErr)
			if undoErr == nil {
				job.Status = JobPartial
				job.RollbackReason = reason + "; " + saveErr.Error()
				if err2 := s.saveFailedJob(saveCtx, job, nil, false); err2 != nil {
					log.Printf("provision save partial %s: %v", job.ProvisioningID, err2)
				} else {
					s.emitFailed(saveCtx, job)
				}
			}
		} else {
			s.emitFailed(saveCtx, job)
		}
		return err
	}

	maps, _ := s.Store.ListMappings(ctx, true)
	checkID, err := s.openStep(ctx, job, StepKindCheck, "", "", "校验绑定")
	if err != nil {
		return fail(err)
	}
	if err := ValidateBinding(plan, maps); err != nil {
		return fail(s.abortStep(ctx, checkID, err))
	}
	if err := s.closeStep(ctx, checkID, StepSucceeded, nil); err != nil {
		return fail(err)
	}

	clusterID, err := s.openStep(ctx, job, StepKindCluster, "", "", "选择集群")
	if err != nil {
		return fail(err)
	}
	cluster, err := s.planCluster(ctx, plan)
	if err != nil {
		return fail(s.abortStep(ctx, clusterID, err))
	}
	// An additional purchase is already pinned. Do not let the ordinary pick
	// move it onto a cluster that happens to have stock.
	anchored, found, err := s.Store.OrderAnchorCluster(ctx, job.OrderID)
	if err != nil {
		return fail(s.abortStep(ctx, clusterID, err))
	}
	if found {
		cluster, err = pinAnchorCluster(cluster, anchored, true)
		if err != nil {
			return fail(s.abortStep(ctx, clusterID, err))
		}
	}
	// The platform picks the cluster every resource of the order is placed in
	// (D12) and writes it on the job before anything is reserved.
	cluster, err = s.selectCluster(ctx, plan, byCode, cluster)
	if err != nil {
		if found && errors.Is(err, ErrNoJointCluster) {
			err = ErrAnchorShort
		}
		return fail(s.abortStep(ctx, clusterID, err))
	}
	if cluster != "" && job.ClusterRef != cluster {
		job.ClusterRef = cluster
		if err := s.Store.UpdateJob(ctx, job); err != nil {
			return fail(s.abortStep(ctx, clusterID, err))
		}
	}
	if err := s.closeStep(ctx, clusterID, StepSucceeded, nil); err != nil {
		return fail(err)
	}
	ctx = inventory.WithCluster(ctx, cluster)
	for _, item := range orderedPlan(plan) {
		sku := byCode[item.SKUCode]
		name := stepLabel(sku.Name, item.Name)
		if name == "" {
			name = stepLabel(sku.SKUCode, item.SKUCode)
		}
		resType := sku.ResourceType
		if resType == "" {
			resType = item.ResourceType
		}
		code := strings.TrimSpace(sku.SKUCode)
		if code == "" {
			code = item.SKUCode
		}
		stepID, err := s.openStep(ctx, job, StepKindProvision, resType, code, name)
		if err != nil {
			return fail(err)
		}
		if err := s.reserveStock(ctx, sku, item); err != nil {
			return fail(s.abortStep(ctx, stepID, err))
		}
		held = append(held, heldStock{sku: sku, item: item})

		inst, undo, err := s.createOne(withProvisionStep(ctx, stepID), job, item, sku)
		tracked := stepUndo{id: stepID, undo: undo}
		if err != nil {
			if undo != nil {
				undos = append(undos, tracked)
			}
			return fail(s.abortStep(ctx, stepID, err))
		}
		created = append(created, inst)
		if undo != nil {
			undos = append(undos, tracked)
		}
		if err := s.closeStep(ctx, stepID, StepSucceeded, nil); err != nil {
			return fail(err)
		}
	}

	bindID, err := s.openStep(ctx, job, StepKindBind, "", "", "写入绑定")
	if err != nil {
		return fail(err)
	}
	if err := s.writeBindings(ctx, created, maps); err != nil {
		return fail(s.abortStep(ctx, bindID, err))
	}
	if err := s.closeStep(ctx, bindID, StepSucceeded, nil); err != nil {
		return fail(err)
	}

	settleID, err := s.openStep(ctx, job, StepKindSettle, "", "", "结算预付")
	if err != nil {
		return fail(err)
	}
	if err := s.settlePrepaid(ctx, job, plan); err != nil {
		return fail(s.abortStep(ctx, settleID, err))
	}
	if err := s.closeStep(ctx, settleID, StepSucceeded, nil); err != nil {
		return fail(err)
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

func (s *Service) emitFailed(ctx context.Context, job Job) {
	if s == nil || s.Notices == nil {
		return
	}
	// the notice goes to the tenant: no cluster or node names in it
	ev, ok := notify.ProvisionEvent(job.TenantID, job.ProvisioningID, job.OrderID, redact.PublicText(job.RollbackReason))
	if !ok {
		return
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		log.Printf("notify provision %s: %v", job.ProvisioningID, err)
	}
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
		if s.agentOn() {
			id, out, err = s.agentProvision(ctx, job, sku, spec, qty)
			if id != "" {
				cid := id
				cluster := inventory.ClusterFrom(ctx)
				undo = func() error { return s.agentRelease(context.Background(), cluster, TypeCompute, cid, job.TenantID) }
			}
			if err != nil {
				return Instance{}, undo, err
			}
			var placed struct {
				PoolID int64 `json:"pool_id"`
			}
			_ = json.Unmarshal(out, &placed)
			if perr := s.verifyPlacement(ctx, inventory.ClusterFrom(ctx), placed.PoolID); perr != nil {
				return Instance{}, undo, perr
			}
			break
		}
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
			// The cluster the order was placed in: every resource is
			// allocated inside it.
			ClusterRef: inventory.ClusterFrom(ctx),
			// A customer order is a dedicated deployment, never a seat on a
			// resident replica that other callers use.
			Exclusive: true,
		})
		if err != nil {
			if errors.Is(err, compute.ErrCapacity) || strings.Contains(strings.ToLower(err.Error()), "insufficient") {
				return Instance{}, nil, fmt.Errorf("%w: %v", ErrInventory, err)
			}
			return Instance{}, nil, err
		}
		cid := id
		undo = func() error { return s.Compute.Release(context.Background(), cid) }
		// An allocator that ignores cluster_ref (an older compute service)
		// must not leave a GPU in another cluster than the rest of the order.
		var placed struct {
			PoolID int64 `json:"pool_id"`
		}
		_ = json.Unmarshal(out, &placed)
		if perr := s.verifyPlacement(ctx, inventory.ClusterFrom(ctx), placed.PoolID); perr != nil {
			return Instance{}, undo, perr
		}
	case TypeStorage:
		if s.agentOn() {
			id, out, err = s.agentProvision(ctx, job, sku, spec, qty)
			if id != "" {
				sid := id
				cluster := inventory.ClusterFrom(ctx)
				undo = func() error { return s.agentRelease(context.Background(), cluster, TypeStorage, sid, job.TenantID) }
			}
			if err != nil {
				return Instance{}, undo, err
			}
			break
		}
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
		if s.agentOn() {
			id, out, err = s.agentProvision(ctx, job, sku, spec, qty)
			if id != "" {
				nid := id
				cluster := inventory.ClusterFrom(ctx)
				undo = func() error { return s.agentRelease(context.Background(), cluster, TypeNetwork, nid, job.TenantID) }
			}
			if err != nil {
				return Instance{}, undo, err
			}
			break
		}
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
		if isDup(err) && sku.ResourceType == TypeCompute {
			// The allocator handed back an instance that already backs another
			// resource row (an old compute service ignoring "exclusive"). It is
			// not ours: refuse it and do NOT release it, or the other order's
			// running instance would be stopped by this job's rollback.
			return Instance{}, nil, fmt.Errorf("%w: 算力实例 %s 已被其他开通任务占用，不能共享，请重试或联系平台", ErrInventory, id)
		}
		if undo == nil {
			return Instance{}, nil, err
		}
		release := undo
		insertErr := err
		return Instance{}, func() error {
			saveCtx := context.WithoutCancel(ctx)
			if uerr := release(); uerr != nil {
				inst.Status = InstCompensate
				if serr := s.Store.InsertInstance(saveCtx, s.Store.DB, inst); serr != nil {
					return errors.Join(uerr, serr)
				}
				return uerr
			}
			return nil
		}, insertErr
	}
	return inst, func() error {
		saveCtx := context.WithoutCancel(ctx)
		if undo != nil {
			if uerr := undo(); uerr != nil {
				if serr := s.Store.SetInstanceStatus(saveCtx, s.Store.DB, inst.InstanceID, InstCompensate, nil, nil); serr != nil {
					return errors.Join(uerr, serr)
				}
				return uerr
			}
		}
		if serr := s.Store.SetInstanceStatus(saveCtx, s.Store.DB, inst.InstanceID, InstFailed, nil, nil); serr != nil {
			return serr
		}
		return nil
	}, nil
}

func fillPlanAmounts(plan []PlanItem) {
	for i := range plan {
		if plan[i].Amount.IsZero() && strings.TrimSpace(plan[i].AmountStr) != "" {
			if d, err := decimal.NewFromString(plan[i].AmountStr); err == nil {
				plan[i].Amount = d
			}
		}
	}
}

func (s *Service) writeBindings(ctx context.Context, created []Instance, maps []Mapping) error {
	idBySKU := map[string]string{}
	for _, inst := range created {
		idBySKU[inst.SKUCode] = inst.InstanceID
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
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
				return err
			}
		}
		if inst.OrderItemID > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE order_item SET resource_instance_id = ? WHERE id = ?`, inst.InstanceID, inst.OrderItemID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func orderedPlan(plan []PlanItem) []PlanItem {
	out := append([]PlanItem(nil), plan...)
	sort.SliceStable(out, func(i, j int) bool {
		return resourceRank(out[i].ResourceType) < resourceRank(out[j].ResourceType)
	})
	return out
}

func resourceRank(resourceType string) int {
	switch resourceType {
	case TypeNetwork:
		return 0
	case TypeStorage:
		return 1
	case TypeCompute:
		return 2
	default:
		return 3
	}
}

func applyUndos(undos []func() error) error {
	var first error
	for i := len(undos) - 1; i >= 0; i-- {
		if undos[i] == nil {
			continue
		}
		if err := undos[i](); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func statusAfterUndo(err error) string {
	if err != nil {
		return JobPartial
	}
	return JobRolledBack
}

func (s *Service) planCluster(ctx context.Context, plan []PlanItem) (string, error) {
	anchor := ""
	remember := func(ref string) error {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return nil
		}
		if anchor == "" {
			anchor = ref
			return nil
		}
		if !strings.EqualFold(anchor, ref) {
			return fmt.Errorf("%w: cluster_ref conflict", ErrInvalid)
		}
		return nil
	}
	for _, item := range plan {
		if item.ResourceType != TypeCompute {
			continue
		}
		spec := ParseSpec(item.SpecJSON)
		ref := strings.TrimSpace(spec.ClusterRef)
		if ref == "" && spec.PoolID > 0 && s != nil && s.Store != nil && s.Store.DB != nil {
			_ = s.Store.DB.QueryRowContext(ctx, `SELECT cluster_ref FROM compute_pool WHERE id = ?`, spec.PoolID).Scan(&ref)
		}
		if err := remember(ref); err != nil {
			return "", err
		}
	}
	for _, item := range plan {
		if item.ResourceType == TypeCompute {
			continue
		}
		if err := remember(ParseSpec(item.SpecJSON).ClusterRef); err != nil {
			return "", err
		}
	}
	return anchor, nil
}

type heldStock struct {
	sku  SKU
	item PlanItem
}

func (s *Service) saveFailedJob(ctx context.Context, job Job, held []heldStock, restoreStock bool) error {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return nil
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if restoreStock {
		if err := restoreStockTx(ctx, tx, s.legacyHeld(held)); err != nil {
			return err
		}
	}
	if err := updateJob(ctx, tx, job); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) restorePartialStock(ctx context.Context, job Job, plan []PlanItem, byCode map[string]SKU) error {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return nil
	}
	held := make([]heldStock, 0, len(plan))
	for _, item := range plan {
		sku, ok := byCode[item.SKUCode]
		if !ok {
			return fmt.Errorf("%w: %s", ErrNotFound, item.SKUCode)
		}
		held = append(held, heldStock{sku: sku, item: item})
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := restoreStockTx(ctx, tx, s.legacyHeld(held)); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE provisioning_job SET status = ? WHERE provisioning_id = ? AND status = ?`,
		JobRolledBack, job.ProvisioningID, JobPartial)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("%w: partial job changed before stock was restored", ErrJobStatus)
	}
	return tx.Commit()
}

// legacyHeld keeps the holds whose stock lives in spec.stock. In report mode a
// storage or network hold is an inventory_hold row that its provider releases,
// so there is no spec.stock counter to give back.
func (s *Service) legacyHeld(held []heldStock) []heldStock {
	out := make([]heldStock, 0, len(held))
	for _, h := range held {
		if s.usesLegacyStock(h.sku) {
			out = append(out, h)
		}
	}
	return out
}

func restoreStockTx(ctx context.Context, tx *sql.Tx, held []heldStock) error {
	ordered := append([]heldStock(nil), held...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].sku.ID < ordered[j].sku.ID })
	for _, h := range ordered {
		if h.sku.ResourceType == TypeCompute || h.sku.ID <= 0 {
			continue
		}
		delta := stockNeed(h.item.Quantity)
		if delta == 0 {
			continue
		}
		var raw sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT spec_json FROM resource_sku WHERE id = ? FOR UPDATE`, h.sku.ID).Scan(&raw); err != nil {
			return err
		}
		next, err := adjustStockJSON(json.RawMessage(raw.String), delta)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE resource_sku SET spec_json = ? WHERE id = ?`, next, h.sku.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) reserveStock(ctx context.Context, sku SKU, item PlanItem) error {
	if !s.usesLegacyStock(sku) {
		return nil
	}
	return s.adjustSKUStock(ctx, sku.ID, -stockNeed(item.Quantity))
}

func (s *Service) releaseStock(ctx context.Context, sku SKU, item PlanItem) error {
	if !s.usesLegacyStock(sku) {
		return nil
	}
	return s.adjustSKUStock(ctx, sku.ID, stockNeed(item.Quantity))
}

func (s *Service) adjustSKUStock(ctx context.Context, skuID int64, delta int) error {
	if s == nil || s.Store == nil || s.Store.DB == nil || skuID <= 0 || delta == 0 {
		return nil
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var raw sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT spec_json FROM resource_sku WHERE id = ? FOR UPDATE`, skuID).Scan(&raw); err != nil {
		return err
	}
	next, err := adjustStockJSON(json.RawMessage(raw.String), delta)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE resource_sku SET spec_json = ? WHERE id = ?`, next, skuID); err != nil {
		return err
	}
	return tx.Commit()
}

// settlePrepaid deducts the amount already priced on the paid order.
// Request ids are stable per order line, so a retry does not charge the line again.
func (s *Service) settlePrepaid(ctx context.Context, job Job, plan []PlanItem) error {
	if s == nil || s.Billing == nil {
		return nil
	}
	for _, it := range plan {
		if it.BillingMode != BillSubscription || it.OrderItemID <= 0 || !it.Amount.GreaterThan(decimal.Zero) {
			continue
		}
		kind := it.ResourceType
		if kind == "" {
			kind = TypeCompute
		}
		price, _ := s.Store.EffectivePriceBySKU(ctx, it.SKUCode, s.now())
		if err := s.Billing.DirectCharge(ctx, DirectChargeReq{
			TenantID:     job.TenantID,
			RequestID:    fmt.Sprintf("%s:%s:%d", kind, job.OrderID, it.OrderItemID),
			SKUCode:      it.SKUCode,
			Kind:         kind,
			Amount:       it.Amount,
			PriceVersion: price.Version,
			Strict:       true,
			CashOnly:     true,
		}); err != nil {
			return err
		}
	}
	return nil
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
