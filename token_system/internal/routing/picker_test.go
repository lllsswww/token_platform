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

func coef(v float64) *float64 { return &v }

func TestNormalizeSelectorNames(t *testing.T) {
	if NormalizeSelector("latency") != SelectorLowestLatency {
		t.Fatal(NormalizeSelector("latency"))
	}
	if NormalizeSelector("least-conn") != SelectorLeastConn {
		t.Fatal(NormalizeSelector("least-conn"))
	}
	if NormalizeSelector("lowest_cost") != SelectorCost {
		t.Fatal(NormalizeSelector("lowest_cost"))
	}
	if NormalizeSelector("nope") != SelectorWeightedRR {
		t.Fatal("unknown selector must stay weighted_rr")
	}
}

func TestLeastConnReserveSpreadsBeforeForward(t *testing.T) {
	book := NewMemoryBook()
	sel := LeastConn{Book: book}
	cands := []snapshot.RouteTarget{{ChannelID: 2, Weight: 50}, {ChannelID: 1, Weight: 1}}
	ctx, slot := WithReserve(context.Background())
	first, err := sel.Select(ctx, "m", cands)
	if err != nil || first.ChannelID != 1 || slot.ChannelID() != 1 {
		t.Fatalf("first=%d slot=%d err=%v", first.ChannelID, slot.ChannelID(), err)
	}
	second, err := sel.Select(context.Background(), "m", cands)
	if err != nil || second.ChannelID != 2 {
		t.Fatalf("second=%d err=%v inflight=%d", second.ChannelID, err, book.Inflight(context.Background(), 1))
	}
	book.Leave(context.Background(), 1, -1)
	book.Leave(context.Background(), 2, 40)
	if book.Inflight(context.Background(), 1) != 0 || book.Inflight(context.Background(), 2) != 0 {
		t.Fatalf("inflight leaked 1=%d 2=%d", book.Inflight(context.Background(), 1), book.Inflight(context.Background(), 2))
	}
	ms, ok := book.LatencyMS(context.Background(), 2)
	if !ok || ms != 40 {
		t.Fatalf("latency=%d ok=%v", ms, ok)
	}
}

func TestSeedLatencyDoesNotClobberRequests(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	book.SeedLatency(ctx, 1, 5)
	book.RecordLatency(ctx, 1, 500)
	book.SeedLatency(ctx, 1, 5)
	ms, ok := book.LatencyMS(ctx, 1)
	if !ok || ms == 5 {
		t.Fatalf("probe seed overwrote request latency: %d ok=%v", ms, ok)
	}
	book.SeedLatency(ctx, 2, 8)
	ms, ok = book.LatencyMS(ctx, 2)
	if !ok || ms != 8 {
		t.Fatalf("seed=%d ok=%v", ms, ok)
	}
	_ = book.SetProbe(ctx, Probe{ChannelID: 3, OK: false, LatencyMs: 1, ConsecutiveFails: 1})
	_ = book.SetProbe(ctx, Probe{ChannelID: 4, OK: true, LatencyMs: 30})
	got, err := (LowestLatency{Book: book}).Select(ctx, "m", []snapshot.RouteTarget{{ChannelID: 3}, {ChannelID: 4}})
	if err != nil || got.ChannelID != 4 {
		t.Fatalf("failed probe must not win on a 1ms sample, got=%d err=%v", got.ChannelID, err)
	}
}

func TestLeastConnIgnoresWeight(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	book.Enter(ctx, 1)
	book.Enter(ctx, 1)
	sel := LeastConn{Book: book}
	got, err := sel.Select(ctx, "m", []snapshot.RouteTarget{
		{ChannelID: 1, Weight: 100},
		{ChannelID: 2, Weight: 1},
	})
	if err != nil || got.ChannelID != 2 {
		t.Fatalf("got=%d err=%v", got.ChannelID, err)
	}
}

func TestLowestLatencyIgnoresWeight(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	_ = book.SetProbe(ctx, Probe{ChannelID: 1, OK: true, LatencyMs: 80})
	_ = book.SetProbe(ctx, Probe{ChannelID: 2, OK: true, LatencyMs: 12})
	sel := LowestLatency{Book: book}
	for i := 0; i < 20; i++ {
		got, err := sel.Select(ctx, "m", []snapshot.RouteTarget{
			{ChannelID: 1, Weight: 50},
			{ChannelID: 2, Weight: 1},
		})
		if err != nil || got.ChannelID != 2 {
			t.Fatalf("i=%d got=%d err=%v", i, got.ChannelID, err)
		}
	}
}

func TestCostUsesCoefNotWeightOrMissingZero(t *testing.T) {
	book := NewMemoryBook()
	ctx := context.Background()
	sel := Cost{Book: book}
	got, err := sel.Select(ctx, "m", []snapshot.RouteTarget{
		{ChannelID: 1, Weight: 100},
		{ChannelID: 2, Weight: 1, CostCoef: coef(9)},
		{ChannelID: 3, Weight: 1, CostCoef: coef(2)},
	})
	if err != nil || got.ChannelID != 3 {
		t.Fatalf("got=%d err=%v", got.ChannelID, err)
	}
	counts := map[int64]int{}
	plain := []snapshot.RouteTarget{{ChannelID: 1, Weight: 1}, {ChannelID: 2, Weight: 1}}
	for i := 0; i < 20; i++ {
		got, err = sel.Select(ctx, "plain", plain)
		if err != nil {
			t.Fatal(err)
		}
		counts[got.ChannelID]++
	}
	if counts[1] == 0 || counts[2] == 0 {
		t.Fatalf("unconfigured cost must not pin one channel: %v", counts)
	}
}

func TestPickerTenantPackage(t *testing.T) {
	book := NewMemoryBook()
	ctx := WithTenantID(context.Background(), 7)
	p := NewPicker(book, SelectorLeastConn, 3, DefaultBreaker())
	snap := &snapshot.Snapshot{
		RouteSelector: SelectorLeastConn,
		Routes: map[string][]snapshot.RouteTarget{
			"m": {
				{ChannelID: 1, TenantID: 8, Weight: 1},
				{ChannelID: 2, TenantID: 0, Weight: 1},
				{ChannelID: 3, TenantID: 7, Weight: 1},
			},
		},
	}
	book.Enter(ctx, 2)
	got, err := p.Pick(ctx, snap, "m")
	if err != nil || got.ChannelID != 3 {
		t.Fatalf("tenant package got=%d err=%v", got.ChannelID, err)
	}
	other := WithTenantID(context.Background(), 9)
	got, err = p.Pick(other, snap, "m")
	if err != nil || got.ChannelID != 2 {
		t.Fatalf("public pool got=%d err=%v", got.ChannelID, err)
	}
	onlyPrivate := &snapshot.Snapshot{Routes: map[string][]snapshot.RouteTarget{
		"m": {{ChannelID: 1, TenantID: 8}},
	}}
	_, err = p.Pick(other, onlyPrivate, "m")
	if !IsNoMapping(err) {
		t.Fatalf("other tenant package must be invisible, err=%v", err)
	}
	hits := book.HitCounts(ctx)
	if hits[SelectorLeastConn][3] != 1 || hits[SelectorLeastConn][2] != 1 {
		t.Fatalf("hits=%v", hits)
	}
}
