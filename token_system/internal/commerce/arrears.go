package commerce

import (
	"context"
	"fmt"
	"time"

	"token_system/internal/notify"
)

type UnpaidBill struct {
	BillNo   string
	TenantID int64
	DueAt    time.Time
	Status   string
}

type TenantArrearsState struct {
	ID           int64
	Status       string
	StatusReason string
	// GraceDays is tenant override. Negative means use the global default.
	GraceDays int
}

type ArrearsDecision struct {
	Skip         bool
	MarkOverdue  []string
	TenantStatus string
	Reason       string
	GraceUntil   *time.Time
}

func issuedUnpaid(status string) bool {
	switch status {
	case BillBilled, BillIssued, BillOverdue:
		return true
	default:
		return false
	}
}

func resolveGraceDays(tenantDays, defaultDays int) int {
	if tenantDays < 0 {
		if defaultDays < 0 {
			return 0
		}
		return defaultDays
	}
	return tenantDays
}

func DecideArrears(now time.Time, tenant TenantArrearsState, unpaid []UnpaidBill, defaultGrace int) ArrearsDecision {
	if tenant.StatusReason == ReasonManual && tenant.Status == TenantSuspended {
		return ArrearsDecision{Skip: true}
	}
	switch tenant.Status {
	case "data_retention", "archived":
		return ArrearsDecision{Skip: true}
	}

	overdue := make([]UnpaidBill, 0, len(unpaid))
	mark := make([]string, 0)
	for _, b := range unpaid {
		if !issuedUnpaid(b.Status) || b.DueAt.IsZero() || !now.After(b.DueAt) {
			continue
		}
		overdue = append(overdue, b)
		if b.Status != BillOverdue {
			mark = append(mark, b.BillNo)
		}
	}
	if len(overdue) == 0 {
		return ArrearsDecision{}
	}

	resolved := resolveGraceDays(tenant.GraceDays, defaultGrace)
	var earliestGraceEnd time.Time
	pastGrace := false
	for _, b := range overdue {
		end := b.DueAt.Add(time.Duration(resolved) * 24 * time.Hour)
		if earliestGraceEnd.IsZero() || end.Before(earliestGraceEnd) {
			earliestGraceEnd = end
		}
		if now.After(end) {
			pastGrace = true
		}
	}
	until := earliestGraceEnd
	if pastGrace {
		return ArrearsDecision{
			MarkOverdue:  mark,
			TenantStatus: TenantSuspended,
			Reason:       ReasonArrears,
			GraceUntil:   &until,
		}
	}
	return ArrearsDecision{
		MarkOverdue:  mark,
		TenantStatus: TenantGracePeriod,
		Reason:       ReasonArrears,
		GraceUntil:   &until,
	}
}

func (s *Service) dueDays() int {
	if s != nil && s.DueDays > 0 {
		return s.DueDays
	}
	return 7
}

func (s *Service) graceDays() int {
	if s != nil && s.GraceDays > 0 {
		return s.GraceDays
	}
	return 7
}

func (s *Service) RepairStatementArrears(ctx context.Context) error {
	if s == nil || s.Store == nil {
		return nil
	}
	n, err := s.Store.ReleaseNonReceivableBills(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		fmt.Printf("billing released %d statement bill(s) from due and overdue\n", n)
	}
	ids, err := s.Store.ListArrearsTenantIDs(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	for _, id := range ids {
		remain, err := s.Store.CountUnpaidOverdue(ctx, id, now)
		if err != nil {
			return err
		}
		if remain > 0 {
			continue
		}
		if err := s.RestoreTenantAfterPayment(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) EvaluateOverdue(ctx context.Context, now time.Time) (int, error) {
	if s == nil || s.Store == nil {
		return 0, nil
	}
	bills, err := s.Store.ListUnpaidIssuedBills(ctx)
	if err != nil {
		return 0, err
	}
	byTenant := map[int64][]UnpaidBill{}
	for _, b := range bills {
		byTenant[b.TenantID] = append(byTenant[b.TenantID], b)
	}
	changed := 0
	for tenantID, unpaid := range byTenant {
		st, err := s.Store.GetTenantArrears(ctx, tenantID)
		if err != nil {
			return changed, err
		}
		dec := DecideArrears(now, st, unpaid, s.graceDays())
		if dec.Skip {
			continue
		}
		for _, no := range dec.MarkOverdue {
			if err := s.Store.MarkBillOverdue(ctx, no, now); err != nil {
				return changed, err
			}
		}
		if dec.TenantStatus == "" {
			continue
		}
		if st.Status == dec.TenantStatus && st.StatusReason == dec.Reason {
			if dec.TenantStatus == TenantGracePeriod {
				_ = s.Store.SetTenantArrears(ctx, tenantID, dec.TenantStatus, dec.Reason, dec.GraceUntil)
			}
			if len(dec.MarkOverdue) > 0 {
				changed++
			}
			continue
		}
		if err := s.Store.SetTenantArrears(ctx, tenantID, dec.TenantStatus, dec.Reason, dec.GraceUntil); err != nil {
			return changed, err
		}
		s.dropTenantTokens(ctx, tenantID)
		if bill, ok := earliestOverdue(now, unpaid); ok {
			s.emitArrears(ctx, tenantID, dec.TenantStatus, bill.BillNo)
		}
		fmt.Printf("billing arrears tenant=%d status=%s reason=%s bills=%d\n", tenantID, dec.TenantStatus, dec.Reason, len(unpaid))
		changed++
	}
	return changed, nil
}

func earliestOverdue(now time.Time, unpaid []UnpaidBill) (UnpaidBill, bool) {
	var chosen UnpaidBill
	found := false
	for _, b := range unpaid {
		if !issuedUnpaid(b.Status) || b.DueAt.IsZero() || !now.After(b.DueAt) {
			continue
		}
		if !found || b.DueAt.Before(chosen.DueAt) {
			chosen = b
			found = true
		}
	}
	return chosen, found
}

func (s *Service) emitArrears(ctx context.Context, tenantID int64, status, billNo string) {
	if s == nil || s.Notices == nil {
		return
	}
	ev, ok := notify.BillingEvent(tenantID, status, billNo)
	if !ok {
		return
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		fmt.Printf("notify arrears tenant=%d: %v\n", tenantID, err)
	}
}

func (s *Service) RestoreTenantAfterPayment(ctx context.Context, tenantID int64) error {
	if tenantID <= 0 {
		return nil
	}
	st, err := s.Store.GetTenantArrears(ctx, tenantID)
	if err != nil {
		return err
	}
	if st.StatusReason == ReasonManual && st.Status == TenantSuspended {
		return nil
	}
	if st.Status != TenantGracePeriod && st.Status != TenantSuspended {
		return nil
	}
	if err := s.Store.SetTenantArrears(ctx, tenantID, TenantActive, "", nil); err != nil {
		return err
	}
	s.dropTenantTokens(ctx, tenantID)
	fmt.Printf("billing restore tenant=%d after payment\n", tenantID)
	if billNo, err := s.Store.LatestBillNo(ctx, tenantID); err == nil && billNo != "" {
		s.emitRestored(ctx, tenantID, billNo)
	}
	return nil
}

func (s *Service) emitRestored(ctx context.Context, tenantID int64, billNo string) {
	if s == nil || s.Notices == nil {
		return
	}
	ev, ok := notify.RestoredEvent(tenantID, billNo)
	if !ok {
		return
	}
	if err := s.Notices.Emit(ctx, ev); err != nil {
		fmt.Printf("notify restore tenant=%d: %v\n", tenantID, err)
	}
}

func (s *Service) restoreIfNoOverdue(ctx context.Context, tenantID int64) error {
	remain, err := s.Store.CountUnpaidOverdue(ctx, tenantID, s.now())
	if err != nil || remain > 0 {
		return err
	}
	return s.RestoreTenantAfterPayment(ctx, tenantID)
}

func (s *Service) dropTenantTokens(ctx context.Context, tenantID int64) {
	if s == nil || s.Tokens == nil {
		return
	}
	hashes, err := s.Store.ListTokenHashesByTenant(ctx, tenantID)
	if err != nil {
		fmt.Printf("billing drop tokens tenant=%d: %v\n", tenantID, err)
		return
	}
	s.Tokens.DropMany(ctx, hashes)
}
