package routing

import (
	"context"
	"sort"

	"token_system/internal/snapshot"
)

// LeastConn picks the candidate with the fewest in-flight forwards.
// Weight is not a share. Equal counts break toward the smaller channel id.
type LeastConn struct {
	Book Book
}

func (s LeastConn) Select(ctx context.Context, _ string, candidates []snapshot.RouteTarget) (snapshot.RouteTarget, error) {
	if len(candidates) == 0 {
		return snapshot.RouteTarget{}, ErrNoHealthy
	}
	ordered := append([]snapshot.RouteTarget(nil), candidates...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ChannelID < ordered[j].ChannelID })
	if s.Book != nil {
		ids := make([]int64, len(ordered))
		for i := range ordered {
			ids[i] = ordered[i].ChannelID
		}
		if idx, ok := s.Book.ReserveLeast(ctx, ids); ok && idx >= 0 && idx < len(ordered) {
			markReserved(ctx, ordered[idx].ChannelID)
			return ordered[idx], nil
		}
	}
	best := ordered[0]
	bestN := inflightOf(ctx, s.Book, best.ChannelID)
	for _, t := range ordered[1:] {
		n := inflightOf(ctx, s.Book, t.ChannelID)
		if n < bestN || (n == bestN && t.ChannelID < best.ChannelID) {
			best = t
			bestN = n
		}
	}
	return best, nil
}

// LowestLatency picks the smallest EWMA, then the last probe latency.
// Channels with no sample stay out of the comparison. If nobody has a sample,
// traffic falls back to weighted round-robin instead of pinning one channel.
type LowestLatency struct {
	Book Book
}

func (s LowestLatency) Select(ctx context.Context, model string, candidates []snapshot.RouteTarget) (snapshot.RouteTarget, error) {
	if len(candidates) == 0 {
		return snapshot.RouteTarget{}, ErrNoHealthy
	}
	known := make([]snapshot.RouteTarget, 0, len(candidates))
	latency := map[int64]int64{}
	for _, t := range candidates {
		ms, ok := latencyOf(ctx, s.Book, t.ChannelID)
		if !ok {
			continue
		}
		known = append(known, t)
		latency[t.ChannelID] = ms
	}
	if len(known) == 0 {
		return pickWeighted(ctx, model, candidates, s.Book)
	}
	best := known[0]
	bestMS := latency[best.ChannelID]
	for _, t := range known[1:] {
		ms := latency[t.ChannelID]
		if ms < bestMS || (ms == bestMS && t.ChannelID < best.ChannelID) {
			best = t
			bestMS = ms
		}
	}
	return best, nil
}

// Cost picks the lowest mapping cost_coef. Customer selling prices are not a cost.
// A missing coefficient is not zero: unconfigured rows do not win, and if nobody
// is configured the picker falls back to weighted round-robin.
type Cost struct {
	Book Book
}

func (s Cost) Select(ctx context.Context, model string, candidates []snapshot.RouteTarget) (snapshot.RouteTarget, error) {
	if len(candidates) == 0 {
		return snapshot.RouteTarget{}, ErrNoHealthy
	}
	bestIdx := -1
	var bestCost float64
	for i, t := range candidates {
		if t.CostCoef == nil || *t.CostCoef < 0 {
			continue
		}
		if bestIdx < 0 || *t.CostCoef < bestCost || (*t.CostCoef == bestCost && t.ChannelID < candidates[bestIdx].ChannelID) {
			bestIdx = i
			bestCost = *t.CostCoef
		}
	}
	if bestIdx < 0 {
		return pickWeighted(ctx, model, candidates, s.Book)
	}
	return candidates[bestIdx], nil
}

func inflightOf(ctx context.Context, book Book, channelID int64) int64 {
	if book == nil || channelID <= 0 {
		return 0
	}
	n := book.Inflight(ctx, channelID)
	if n < 0 {
		return 0
	}
	return n
}

func latencyOf(ctx context.Context, book Book, channelID int64) (int64, bool) {
	if book == nil || channelID <= 0 {
		return 0, false
	}
	if ms, ok := book.LatencyMS(ctx, channelID); ok && ms >= 0 {
		return ms, true
	}
	if pr, ok := book.ProbeOf(ctx, channelID); ok && pr.OK && pr.LatencyMs >= 0 {
		return pr.LatencyMs, true
	}
	return 0, false
}

func pickWeighted(ctx context.Context, model string, candidates []snapshot.RouteTarget, book Book) (snapshot.RouteTarget, error) {
	return (WeightedRR{Book: book}).Select(ctx, model, candidates)
}
