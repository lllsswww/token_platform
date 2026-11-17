package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"token_system/internal/notify"
)

// Force release is the platform's way out of a provisioning job that ended
// badly and left resources behind (batch 2B, §3.1). It is not the tenant's
// "release": that one only works on an ACTIVE job and is the tenant's own
// decision. Here the platform takes the resources back, writes down why, and
// puts the job into a final state.
//
// What may be force-released: a job in FAILED, ROLLED_BACK or PARTIAL, together
// with all of its instances that are not RELEASED yet (FAILED and COMPENSATE
// ones, and the CREATING or RUNNING half-products of such a job). A job that is
// ACTIVE (its RUNNING instances belong to the tenant), PENDING or PROVISIONING
// (someone is working on it) is refused.
//
// Differences from ReleaseInstance, on purpose:
//   - the job gate above, and a platform-written reason on the job;
//   - the job ends as ROLLED_BACK, stamped with the reason (ReleaseInstance never
//     touches the job);
//   - spec.stock is not given back instance by instance. A job that failed has
//     already returned its stock (ROLLED_BACK), and a PARTIAL job gets it back
//     once, here, in the same transaction that closes the job. Doing what
//     ReleaseInstance does would count the stock twice;
//   - inventory_hold rows of the released instances are deleted in the same
//     transaction as the status change, whatever provider is wired in.
//
// It is safe to call again after a failure: the provider calls tolerate
// "already released", the database changes are one transaction, and nothing is
// recorded as released until every provider call has succeeded.

const (
	// ForceReleaseMinReason is the shortest reason (in characters) the platform
	// must give. The HTTP layer enforces it too.
	ForceReleaseMinReason = 10
	// ForceReleaseMaxTicket is the longest ticket number accepted.
	ForceReleaseMaxTicket = 64

	// ForceTargetJob / ForceTargetInstance say what an id in a force release
	// request names. Either way the whole job is released: a job's instances are
	// bound to one another.
	ForceTargetJob      = "job"
	ForceTargetInstance = "instance"

	forceReleasedPrefix = "平台强制释放："
	forceReasonMaxRunes = 500 // provisioning_job.rollback_reason is VARCHAR(512)
)

// isForceReleased tells a job the platform has force-released. The mark is the
// start of rollback_reason, so it needs no schema change and survives restarts.
func isForceReleased(job Job) bool {
	return strings.HasPrefix(job.RollbackReason, forceReleasedPrefix)
}

// ForceReleaseOpts is what the platform operator supplies.
type ForceReleaseOpts struct {
	Reason   string
	TicketNo string
}

// ForceInstanceImpact is one instance in the impact summary.
type ForceInstanceImpact struct {
	InstanceID    string `json:"instance_id"`
	SKUCode       string `json:"sku_code"`
	SKUName       string `json:"sku_name,omitempty"`
	ResourceType  string `json:"resource_type"`
	Status        string `json:"status"`
	ClusterRef    string `json:"cluster_ref,omitempty"`
	GPUCount      int    `json:"gpu_count,omitempty"`
	CapacityGB    int    `json:"capacity_gb,omitempty"`
	BandwidthMbps int    `json:"bandwidth_mbps,omitempty"`
	// Action is "release" (will be released) or "already_released".
	Action string `json:"action"`
	// Hold is true when an inventory_hold row is still held for the instance.
	Hold bool `json:"inventory_hold"`
}

// ForceTotals is what a force release gives back.
type ForceTotals struct {
	ToRelease       int `json:"to_release"`
	AlreadyReleased int `json:"already_released"`
	GPUCount        int `json:"gpu_count"`
	CapacityGB      int `json:"capacity_gb"`
	BandwidthMbps   int `json:"bandwidth_mbps"`
	Holds           int `json:"holds"`
}

// ForceReleasePlan is the impact summary: what a force release of this target
// would do right now, or why it is refused.
type ForceReleasePlan struct {
	TargetType     string `json:"target_type"`
	TargetID       string `json:"target_id"`
	ProvisioningID string `json:"provisioning_id"`
	OrderID        string `json:"order_id"`
	TenantID       int64  `json:"tenant_id"`
	JobStatus      string `json:"job_status"`
	RollbackReason string `json:"rollback_reason,omitempty"`
	Eligible       bool   `json:"eligible"`
	BlockedCode    string `json:"blocked_code,omitempty"`
	BlockedReason  string `json:"blocked_reason,omitempty"`
	// NothingToDo is true when the job is already closed and every instance is
	// released: calling again changes nothing.
	NothingToDo bool                  `json:"nothing_to_do"`
	Instances   []ForceInstanceImpact `json:"instances"`
	Totals      ForceTotals           `json:"totals"`
	// Refund is always "none": a force release never refunds on its own.
	Refund string `json:"refund"`
	Notice string `json:"notice"`
}

// ForceReleaseResult is what a force release did.
type ForceReleaseResult struct {
	Job            Job
	Plan           ForceReleasePlan // the state just before the release
	PreviousStatus string           // job status just before the release
	// Released lists the instances this call released (empty when NoOp).
	Released []string
	// NoOp is true when there was nothing left to do (a repeated call).
	NoOp bool
	// Notified is true when the tenant's notice was written (or already existed).
	Notified bool
}

const forceRefundNotice = "强制释放不会自动退款，订单款项由财务走红字流程。"

// forceBlock says whether a job in this status may be force-released, with the
// error code and a reason fit for the operator when it may not.
func forceBlock(status string) (code, reason string) {
	switch status {
	case JobFailed, JobRolledBack, JobPartial:
		return "", ""
	case JobActive:
		return CodeForceReleaseNotAllowed, "该任务已开通成功（ACTIVE），其运行中的资源属于租户，不能强制释放；请由租户自己释放。"
	case JobPending, JobProvisioning:
		return CodeForceReleaseInProgress, "该任务仍在开通中，请等它结束（失败或回滚）后再处理。"
	default:
		return CodeForceReleaseNotAllowed, "任务状态为 " + status + "，不在可强制释放的范围内（失败、已回滚、部分回滚）。"
	}
}

func blockedError(code, reason string) error {
	if code == CodeForceReleaseInProgress {
		return fmt.Errorf("%w: %s", ErrForceReleaseInProgress, reason)
	}
	return fmt.Errorf("%w: %s", ErrForceReleaseActive, reason)
}

// resolveForceJob finds the job a target names.
func (s *Service) resolveForceJob(ctx context.Context, targetType, id string) (Job, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Job{}, ErrNotFound
	}
	var provisioningID string
	switch targetType {
	case ForceTargetJob:
		provisioningID = id
	case ForceTargetInstance:
		inst, err := s.Store.GetInstance(ctx, id)
		if err != nil {
			return Job{}, notFoundIfNoRows(err)
		}
		provisioningID = inst.ProvisioningID
	default:
		return Job{}, fmt.Errorf("%w: target_type", ErrInvalid)
	}
	job, err := s.Store.GetJob(ctx, provisioningID)
	if err != nil {
		return Job{}, notFoundIfNoRows(err)
	}
	return job, nil
}

func notFoundIfNoRows(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// PlanForceRelease builds the impact summary for a job or an instance id. It
// changes nothing. A target that may not be force-released still returns a plan
// (Eligible false, with the reason), so the console can say why.
func (s *Service) PlanForceRelease(ctx context.Context, targetType, id string) (ForceReleasePlan, error) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return ForceReleasePlan{}, ErrInvalid
	}
	job, err := s.resolveForceJob(ctx, targetType, id)
	if err != nil {
		return ForceReleasePlan{}, err
	}
	return s.buildForcePlan(ctx, job, targetType, strings.TrimSpace(id))
}

func (s *Service) buildForcePlan(ctx context.Context, job Job, targetType, targetID string) (ForceReleasePlan, error) {
	insts := append([]Instance(nil), job.Instances...)
	if err := s.Store.attachClusters(ctx, insts); err != nil {
		return ForceReleasePlan{}, err
	}
	ids := make([]string, 0, len(insts))
	for _, in := range insts {
		ids = append(ids, in.InstanceID)
	}
	held, err := s.heldHolders(ctx, ids)
	if err != nil {
		return ForceReleasePlan{}, err
	}
	plan := ForceReleasePlan{
		TargetType:     targetType,
		TargetID:       targetID,
		ProvisioningID: job.ProvisioningID,
		OrderID:        job.OrderID,
		TenantID:       job.TenantID,
		JobStatus:      job.Status,
		RollbackReason: job.RollbackReason,
		Instances:      make([]ForceInstanceImpact, 0, len(insts)),
		Refund:         "none",
		Notice:         forceRefundNotice,
	}
	code, reason := forceBlock(job.Status)
	plan.Eligible = code == ""
	plan.BlockedCode, plan.BlockedReason = code, reason
	pending := 0
	for _, in := range insts {
		spec := ParseSpec(in.SpecJSON)
		row := ForceInstanceImpact{
			InstanceID:    in.InstanceID,
			SKUCode:       in.SKUCode,
			SKUName:       in.SKUName,
			ResourceType:  in.ResourceType,
			Status:        in.Status,
			ClusterRef:    in.ClusterRef,
			GPUCount:      spec.GPUCount,
			CapacityGB:    spec.CapacityGB,
			BandwidthMbps: spec.BandwidthMbps,
			Action:        "release",
			Hold:          held[in.InstanceID],
		}
		if in.Status == InstReleased {
			row.Action = "already_released"
			plan.Totals.AlreadyReleased++
		} else {
			pending++
			plan.Totals.ToRelease++
			plan.Totals.GPUCount += row.GPUCount
			plan.Totals.CapacityGB += row.CapacityGB
			plan.Totals.BandwidthMbps += row.BandwidthMbps
		}
		if row.Hold {
			plan.Totals.Holds++
		}
		plan.Instances = append(plan.Instances, row)
	}
	plan.NothingToDo = plan.Eligible && pending == 0 && job.Status == JobRolledBack
	return plan, nil
}

// heldHolders reports which of the instance ids still hold inventory.
func (s *Service) heldHolders(ctx context.Context, ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.Store.DB.QueryContext(ctx,
		`SELECT DISTINCT holder FROM inventory_hold WHERE holder IN (`+placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = true
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// ForceRelease releases the job a target names, closes it as ROLLED_BACK with
// the reason, tells the tenant, and says what it did. See the comment at the top
// of the file for what it may touch.
func (s *Service) ForceRelease(ctx context.Context, targetType, id string, opts ForceReleaseOpts) (ForceReleaseResult, error) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return ForceReleaseResult{}, ErrInvalid
	}
	reason := strings.TrimSpace(opts.Reason)
	if utf8.RuneCountInString(reason) < ForceReleaseMinReason {
		return ForceReleaseResult{}, fmt.Errorf("%w: 请填写强制释放的原因（至少 %d 个字）", ErrInvalid, ForceReleaseMinReason)
	}
	ticket := strings.TrimSpace(opts.TicketNo)
	if utf8.RuneCountInString(ticket) > ForceReleaseMaxTicket {
		return ForceReleaseResult{}, fmt.Errorf("%w: 工单号不能超过 %d 个字符", ErrInvalid, ForceReleaseMaxTicket)
	}
	job, err := s.resolveForceJob(ctx, targetType, id)
	if err != nil {
		return ForceReleaseResult{}, err
	}
	var res ForceReleaseResult
	err = s.withProvisionLock(ctx, job.ProvisioningID, func(ctx context.Context) error {
		var inner error
		res, inner = s.forceReleaseLocked(ctx, targetType, strings.TrimSpace(id), job.ProvisioningID, reason, ticket)
		return inner
	})
	if errors.Is(err, ErrProvisioningBusy) {
		err = fmt.Errorf("%w: 这个任务正在被其他请求处理，请稍后再试", ErrForceReleaseInProgress)
	}
	return res, err
}

func (s *Service) forceReleaseLocked(ctx context.Context, targetType, targetID, provisioningID, reason, ticket string) (ForceReleaseResult, error) {
	var res ForceReleaseResult
	// Read again under the lock: the job may have changed since the caller looked.
	job, err := s.Store.GetJob(ctx, provisioningID)
	if err != nil {
		return res, notFoundIfNoRows(err)
	}
	plan, err := s.buildForcePlan(ctx, job, targetType, targetID)
	if err != nil {
		return res, err
	}
	res.Plan, res.PreviousStatus, res.Job = plan, job.Status, job
	if !plan.Eligible {
		return res, blockedError(plan.BlockedCode, plan.BlockedReason)
	}

	var pending []Instance
	for _, in := range job.Instances {
		if in.Status != InstReleased {
			pending = append(pending, in)
		}
	}
	if len(pending) == 0 && job.Status == JobRolledBack {
		// A repeated call. Nothing to release; the notice is written again only
		// because its dedup key makes that harmless, so a first notice that was
		// lost gets another chance.
		res.NoOp = true
		if isForceReleased(job) {
			res.Notified = s.notifyForceReleased(ctx, job, forceReasonOf(job))
		}
		return res, nil
	}
	for _, in := range pending {
		if in.TenantID != job.TenantID {
			// A job's instances all belong to its tenant. Anything else is a data
			// fault; releasing it could take resources from another tenant.
			return res, fmt.Errorf("%w: 实例 %s 的归属租户与任务不一致，请人工核对后处理", ErrInvalid, in.InstanceID)
		}
	}

	// Provider side first. Nothing is marked released until all of it worked, so
	// a failure leaves the job and the instances as they were and a second call
	// starts over (a provider tolerates "already released").
	for _, in := range pending {
		if err := s.releaseProvider(ctx, in); err != nil {
			log.Printf("force release %s: release %s (%s): %v", job.ProvisioningID, in.InstanceID, in.ResourceType, err)
			return res, fmt.Errorf("%w: 无法释放 %s（%s），底层资源释放失败；任务和资源状态保持不变，修复后可再次强制释放",
				ErrForceReleaseProvider, in.InstanceID, resourceTypeText(in.ResourceType))
		}
	}

	now := s.now()
	var held []heldStock
	if job.Status == JobPartial {
		held = s.partialHeldStock(ctx, job)
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	holders := make([]any, 0, len(pending))
	for _, in := range pending {
		if err := s.Store.SetInstanceStatus(ctx, tx, in.InstanceID, InstReleased, in.BoundInstanceIDs, &now); err != nil {
			return res, err
		}
		if err := s.Store.DeactivateBindings(ctx, tx, in.InstanceID); err != nil {
			return res, err
		}
		holders = append(holders, in.InstanceID)
	}
	if len(holders) > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM inventory_hold WHERE holder IN (`+placeholders(len(holders))+`)`, holders...); err != nil {
			return res, err
		}
	}
	if len(held) > 0 {
		if err := restoreStockTx(ctx, tx, s.legacyHeld(held)); err != nil {
			return res, err
		}
	}
	upd, err := tx.ExecContext(ctx, `
		UPDATE provisioning_job SET status = ?, rollback_reason = ?, finished_at = ?
		WHERE provisioning_id = ? AND status = ?`,
		JobRolledBack, forceReasonText(reason, ticket, job), now, job.ProvisioningID, job.Status)
	if err != nil {
		return res, err
	}
	if n, _ := upd.RowsAffected(); n == 0 {
		return res, fmt.Errorf("%w: 任务状态在释放过程中发生了变化，请刷新后重试", ErrJobStatus)
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}

	for _, in := range pending {
		res.Released = append(res.Released, in.InstanceID)
	}
	out, err := s.Store.GetJob(ctx, job.ProvisioningID)
	if err != nil {
		return res, err
	}
	res.Job = out
	res.Notified = s.notifyForceReleased(ctx, out, reason)
	return res, nil
}

// partialHeldStock lists what a PARTIAL job still holds in spec.stock: the plan
// of the job, with the quantities it reserved. A SKU that no longer exists is
// skipped (its counter is gone with it).
func (s *Service) partialHeldStock(ctx context.Context, job Job) []heldStock {
	plan := hydratedPlan(job.PlanJSON)
	skus, err := s.Store.ListSKUs(ctx, "", "")
	if err != nil {
		log.Printf("force release %s: stock not restored, cannot list skus: %v", job.ProvisioningID, err)
		return nil
	}
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	held := make([]heldStock, 0, len(plan))
	for _, item := range plan {
		sku, ok := byCode[item.SKUCode]
		if !ok {
			log.Printf("force release %s: sku %s is gone, its stock is not restored", job.ProvisioningID, item.SKUCode)
			continue
		}
		held = append(held, heldStock{sku: sku, item: item})
	}
	return held
}

// forceReasonText is the rollback_reason of a force-released job:
//
//	平台强制释放：<reason>（工单 <ticket>） ｜原状态 PARTIAL，原因：<what it said before>
//
// Cut at forceReasonMaxRunes, so a long earlier reason is what gets shortened.
func forceReasonText(reason, ticket string, prev Job) string {
	var b strings.Builder
	b.WriteString(forceReleasedPrefix)
	b.WriteString(reason)
	if ticket != "" {
		b.WriteString("（工单 " + ticket + "）")
	}
	b.WriteString(" ｜原状态 " + prev.Status)
	if old := strings.TrimSpace(prev.RollbackReason); old != "" && !isForceReleased(prev) {
		b.WriteString("，原因：" + old)
	}
	text := b.String()
	if r := []rune(text); len(r) > forceReasonMaxRunes {
		text = string(r[:forceReasonMaxRunes])
	}
	return text
}

// forceReasonOf is the operator's reason as written by forceReasonText.
func forceReasonOf(job Job) string {
	text := strings.TrimPrefix(job.RollbackReason, forceReleasedPrefix)
	for _, sep := range []string{"（工单 ", " ｜原状态"} {
		if i := strings.Index(text, sep); i >= 0 {
			text = text[:i]
		}
	}
	return strings.TrimSpace(text)
}

// notifyForceReleased writes the tenant's notice. A failure is logged, not
// returned: the resources are already released and the notice can be written by
// a repeated call (same dedup key).
func (s *Service) notifyForceReleased(ctx context.Context, job Job, reason string) bool {
	if s == nil || s.Notices == nil {
		return false
	}
	ev, ok := notify.ForceReleaseEvent(job.TenantID, job.ProvisioningID, job.OrderID, reason)
	if !ok {
		return false
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		log.Printf("notify force release %s: %v", job.ProvisioningID, err)
		return false
	}
	return true
}

func resourceTypeText(t string) string {
	switch t {
	case TypeCompute:
		return "GPU"
	case TypeStorage:
		return "存储"
	case TypeNetwork:
		return "网络"
	case TypeToken:
		return "Token"
	default:
		return t
	}
}
