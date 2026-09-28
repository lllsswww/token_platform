package admission

import (
	"testing"
	"time"

	"token_system/internal/snapshot"
)

func TestQuotaWarn80And90Once(t *testing.T) {
	s := NewStack(NewMemoryCounter(), FailAllow, CombineInherit, 8)
	s.Now = func() time.Time { return time.Date(2026, 9, 23, 8, 0, 0, 0, time.UTC) }
	snap := &snapshot.Snapshot{
		Quotas: []snapshot.QuotaRule{{Scope: ScopeTenant, ScopeID: 7, Period: PeriodMonthly, LimitValue: 10}},
	}
	dims := Dims{TenantID: 7, TokenID: 3}
	var got []int
	s.OnQuotaWarn = func(w QuotaWarn) {
		got = append(got, w.Pct)
		if w.TenantID != 7 || w.Period != "202609" || w.Limit != 10 {
			t.Fatalf("warn payload %+v", w)
		}
	}
	for i := 0; i < 10; i++ {
		_, d, err := s.ReserveQuota(nil, snap, dims)
		if err != nil || !d.Allow {
			t.Fatalf("allow %d %+v %v", i, d, err)
		}
	}
	count := map[int]int{}
	for _, pct := range got {
		count[pct]++
	}
	if count[80] != 1 || count[90] != 1 {
		t.Fatalf("want one 80 and one 90, got %v", got)
	}
}

func TestClosedNotifyChannelStillAllowsQuota(t *testing.T) {
	s := NewStack(NewMemoryCounter(), FailAllow, CombineInherit, 8)
	s.WarnPct = []int{1}
	ch := make(chan QuotaWarn)
	close(ch)
	s.OnQuotaWarn = func(w QuotaWarn) {
		TrySendQuota(ch, w)
	}
	snap := &snapshot.Snapshot{
		Quotas: []snapshot.QuotaRule{{Scope: ScopeTenant, ScopeID: 2, Period: PeriodMonthly, LimitValue: 100}},
	}
	_, d, err := s.ReserveQuota(nil, snap, Dims{TenantID: 2, TokenID: 1})
	if err != nil || !d.Allow {
		t.Fatalf("closed channel must not fail allow %+v %v", d, err)
	}
}

func TestPanickingQuotaWarnStillAllows(t *testing.T) {
	s := NewStack(NewMemoryCounter(), FailAllow, CombineInherit, 8)
	s.WarnPct = []int{1}
	s.OnQuotaWarn = func(QuotaWarn) { panic("notify down") }
	snap := &snapshot.Snapshot{
		Quotas: []snapshot.QuotaRule{{Scope: ScopeTenant, ScopeID: 2, Period: PeriodMonthly, LimitValue: 100}},
	}
	_, d, err := s.ReserveQuota(nil, snap, Dims{TenantID: 2, TokenID: 1})
	if err != nil || !d.Allow {
		t.Fatalf("callback panic must not fail allow %+v %v", d, err)
	}
}
