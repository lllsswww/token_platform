package billing

import (
	"errors"
	"testing"
	"time"
)

var pwNow = time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)

func pwPlan(version int, tenant int64, from time.Duration, to *time.Duration) PricePlan {
	p := PricePlan{
		PublicModel: "m", TenantID: tenant, Version: version, Status: PricePublished,
		HasEffective: true, EffectiveFrom: pwNow.Add(from),
	}
	if to != nil {
		p.HasEffectiveTo = true
		p.EffectiveTo = pwNow.Add(*to)
	}
	return p
}

func dur(d time.Duration) *time.Duration { return &d }

func TestInForceWindowBoundaries(t *testing.T) {
	cases := []struct {
		name string
		p    PricePlan
		want bool
	}{
		{"no end", pwPlan(1, 0, -time.Hour, nil), true},
		{"end ahead", pwPlan(1, 0, -time.Hour, dur(time.Hour)), true},
		// effective_to is exclusive: at the end instant the price is gone
		{"end is now", pwPlan(1, 0, -time.Hour, dur(0)), false},
		{"end one second ago", pwPlan(1, 0, -time.Hour, dur(-time.Second)), false},
		{"end one second ahead", pwPlan(1, 0, -time.Hour, dur(time.Second)), true},
		{"not started", pwPlan(1, 0, time.Second, dur(time.Hour)), false},
		{"starts exactly now", pwPlan(1, 0, 0, dur(time.Hour)), true},
	}
	for _, tc := range cases {
		if got := tc.p.InForce(pwNow); got != tc.want {
			t.Errorf("%s: InForce=%v want %v", tc.name, got, tc.want)
		}
	}
	retired := pwPlan(1, 0, -time.Hour, nil)
	retired.Status = PriceRetired
	if retired.InForce(pwNow) {
		t.Error("retired plan must never be in force")
	}
	draft := PricePlan{Status: PriceDraft}
	if draft.InForce(pwNow) {
		t.Error("draft must never be in force")
	}
}

// A promotional version that has ended hands the model back to the base price,
// and with no base price left there is nothing to charge.
func TestSelectPriceSkipsEndedWindow(t *testing.T) {
	base := pwPlan(1, 0, -48*time.Hour, nil)
	promo := pwPlan(2, 0, -24*time.Hour, dur(-time.Minute))
	got, ok := SelectPrice([]PricePlan{base, promo}, "m", 0, pwNow)
	if !ok || got.Version != 1 {
		t.Fatalf("ended promo must fall back to base: %+v ok=%v", got, ok)
	}
	liveStill := pwPlan(2, 0, -24*time.Hour, dur(time.Minute))
	got, ok = SelectPrice([]PricePlan{base, liveStill}, "m", 0, pwNow)
	if !ok || got.Version != 2 {
		t.Fatalf("promo still running must win: %+v", got)
	}
	if _, ok := SelectPrice([]PricePlan{promo}, "m", 0, pwNow); ok {
		t.Fatal("an ended price with nothing under it must not be selectable")
	}
	contract := pwPlan(3, 7, -time.Hour, dur(-time.Second))
	got, ok = SelectPrice([]PricePlan{base, contract}, "m", 7, pwNow)
	if !ok || got.TenantID != 0 {
		t.Fatalf("ended contract price must fall back to list price: %+v", got)
	}
}

func TestDTOCarriesEffectiveTo(t *testing.T) {
	p := pwPlan(1, 0, -time.Hour, dur(time.Hour))
	dto := p.ToDTO()
	if dto.EffectiveTo == "" {
		t.Fatal("effective_to missing from DTO")
	}
	if got, err := time.Parse(time.RFC3339Nano, dto.EffectiveTo); err != nil || !got.Equal(p.EffectiveTo) {
		t.Fatalf("effective_to round trip: %q %v", dto.EffectiveTo, err)
	}
	if open := pwPlan(1, 0, -time.Hour, nil).ToDTO(); open.EffectiveTo != "" {
		t.Fatalf("no end must be omitted, got %q", open.EffectiveTo)
	}
}

func TestInvalidWindowMapsTo400(t *testing.T) {
	code, _ := MapRPCError(errors.Join(ErrInvalidWindow))
	if code != 400 {
		t.Fatalf("status = %d", code)
	}
}
