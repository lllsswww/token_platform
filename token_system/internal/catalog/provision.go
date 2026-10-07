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
	"token_system/internal/notify"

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
	for i := range plan {
		if plan[i].Amount.IsZero() && strings.TrimSpace(plan[i].AmountStr) != "" {
			if d, err := decimal.NewFromString(plan[i].AmountStr); err == nil {
				plan[i].Amount = d
			}
		}
	}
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
		if err := s.Store.UpdateJob(ctx, job); err != nil {
			log.Printf("provision save %s: %v", job.ProvisioningID, err)
		} else {
			s.emitFailed(ctx, job)
		}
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

	if err := s.settlePrepaid(ctx, job, plan); err != nil {
		return fail(err)
	}
	if err := s.grantBundleCredits(ctx, job, plan); err != nil {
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
	ev, ok := notify.ProvisionEvent(job.TenantID, job.ProvisioningID, job.OrderID, job.RollbackReason)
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
	return s.adjustSKUStock(ctx, sku.ID, -stockNeed(item.Quantity))
}

func (s *Service) releaseStock(ctx context.Context, sku SKU, item PlanItem) error {
	if sku.ResourceType == TypeCompute {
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

func (s *Service) grantBundleCredits(ctx context.Context, job Job, plan []PlanItem) error {
	if s == nil || s.Credits == nil || job.TenantID <= 0 {
		return nil
	}
	amt := bundleTokenCredit(plan)
	if amt.LessThanOrEqual(decimal.Zero) {
		return nil
	}
	bundleID, currency, err := s.orderCreditMeta(ctx, job.OrderID)
	if err != nil {
		return err
	}
	months := 1
	if bundleID > 0 && s.Store != nil {
		b, berr := s.Store.GetBundle(ctx, bundleID)
		if berr != nil && !errors.Is(berr, sql.ErrNoRows) {
			return berr
		}
		if berr == nil && b.HasDuration && b.DurationMonths > 0 {
			months = b.DurationMonths
		}
	}
	return s.Credits.GrantWallet(ctx, GrantWalletReq{
		TenantID:  job.TenantID,
		Kind:      "bundle",
		BundleID:  bundleID,
		OrderNo:   job.OrderID,
		Remaining: amt,
		Currency:  currency,
		ExpireAt:  s.now().AddDate(0, months, 0),
	})
}

func (s *Service) orderCreditMeta(ctx context.Context, orderNo string) (int64, string, error) {
	if s == nil || s.Store == nil || s.Store.DB == nil || strings.TrimSpace(orderNo) == "" {
		return 0, "", nil
	}
	var bundleID sql.NullInt64
	var currency sql.NullString
	err := s.Store.DB.QueryRowContext(ctx, "SELECT bundle_id, currency FROM `order` WHERE order_no = ?", orderNo).Scan(&bundleID, &currency)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	id := int64(0)
	if bundleID.Valid {
		id = bundleID.Int64
	}
	cur := ""
	if currency.Valid {
		cur = currency.String
	}
	return id, cur, nil
}

// bundleTokenCredit is the prepaid token amount on an order, in settlement money.
// Only subscription lines with an order item are included: those are the lines
// settlePrepaid has already collected in cash. Amount is not serialized on the
// provisioning plan, so a retry must read AmountStr.
func bundleTokenCredit(items []PlanItem) decimal.Decimal {
	amt := decimal.Zero
	for _, it := range items {
		if it.ResourceType != TypeToken || it.BillingMode != BillSubscription || it.OrderItemID <= 0 {
			continue
		}
		amt = amt.Add(planLineAmount(it))
	}
	return amt
}

func planLineAmount(it PlanItem) decimal.Decimal {
	if it.Amount.GreaterThan(decimal.Zero) {
		return it.Amount
	}
	raw := strings.TrimSpace(it.AmountStr)
	if raw == "" {
		return decimal.Zero
	}
	d, err := decimal.NewFromString(raw)
	if err != nil || d.LessThanOrEqual(decimal.Zero) {
		return decimal.Zero
	}
	return d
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
