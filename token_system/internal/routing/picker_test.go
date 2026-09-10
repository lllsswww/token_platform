package routing

import (
	"context"
	"testing"

	"token_system/internal/snapshot"
)

func TestProbeURL(t *testing.T) {
	got := ProbeURL("http://127.0.0.1:18080/v1", "")
	if got != "http://127.0.0.1:18080/" {
		t.Fatalf("empty path: %s", got)
	}
	got = ProbeURL("http://127.0.0.1:18080/v1", "/healthz")
	if got != "http://127.0.0.1:18080/healthz" {
		t.Fatalf("healthz: %s", got)
	}
	got = ProbeURL("http://127.0.0.1:18080/v1", "http://127.0.0.1:9/custom")
	if got != "http://127.0.0.1:9/custom" {
		t.Fatalf("absolute: %s", got)
	}
}

func TestWeightedRRRatio(t *testing.T) {
	book := NewMemoryBook()
	sel := WeightedRR{Book: book}
	cands := []snapshot.RouteTarget{
		{ChannelID: 1, Weight: 3},
		{ChannelID: 2, Weight: 1},
	}
	counts := map[int64]int{}
	ctx := context.Background()
	for i := 0; i < 400; i++ {
		got, err := sel.Select(ctx, "m", cands)
		if err != nil {
			t.Fatal(err)
		}
		counts[got.ChannelID]++
	}
	if counts[1] != 300 || counts[2] != 100 {
		t.Fatalf("counts=%v", counts)
	}
}

func TestPickerSkipsUnhealthyAndEmptyIsNoHealthy(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	_ = book.SetProbe(ctx, Probe{ChannelID: 1, OK: false, ConsecutiveFails: 5})
	_ = book.SetProbe(ctx, Probe{ChannelID: 2, OK: true})
	p := NewPicker(book, SelectorWeightedRR, 3, DefaultBreaker())
	snap := &snapshot.Snapshot{
		RouteSelector: SelectorWeightedRR,
		Routes: map[string][]snapshot.RouteTarget{
			"m": {
				{ChannelID: 1, UpstreamModel: "a", Weight: 10},
				{ChannelID: 2, UpstreamModel: "b", Weight: 1},
			},
		},
	}
	for i := 0; i < 20; i++ {
		got, err := p.Pick(ctx, snap, "m")
		if err != nil {
			t.Fatal(err)
		}
		if got.ChannelID != 2 {
			t.Fatalf("picked %d", got.ChannelID)
		}
	}

	_, err := p.Pick(ctx, snap, "missing")
	if !IsNoMapping(err) {
		t.Fatalf("missing model err=%v", err)
	}

	_ = book.SetProbe(ctx, Probe{ChannelID: 2, OK: false, ConsecutiveFails: 5})
	_, err = p.Pick(ctx, snap, "m")
	if !IsNoHealthy(err) {
		t.Fatalf("want no healthy, got %v", err)
	}
}

func TestPickerSkipsOpenBreaker(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	pol := DefaultBreaker()
	pol.MinRequests = 3
	pol.FailRate = 0.5
	for i := 0; i < 5; i++ {
		book.RecordResult(ctx, 1, false, pol)
	}
	p := NewPicker(book, SelectorWeightedRR, 3, pol)
	snap := &snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"m": {
				{ChannelID: 1, Weight: 1},
				{ChannelID: 2, Weight: 1},
			},
		},
	}
	got, err := p.Pick(ctx, snap, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelID != 2 {
		t.Fatalf("picked %d, breaker=%+v", got.ChannelID, book.BreakerOf(ctx, 1))
	}
}

func TestUnknownProbeIsEligible(t *testing.T) {
	p := NewPicker(NewMemoryBook(), SelectorWeightedRR, 3, DefaultBreaker())
	got, err := p.Pick(context.Background(), &snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"m": {{ChannelID: 9, Weight: 1}},
		},
	}, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got.ChannelID != 9 {
		t.Fatalf("channel=%d", got.ChannelID)
	}
}
