package routing

import (
	"context"
	"errors"
	"sort"

	"token_system/internal/snapshot"
)

type Selector interface {
	Select(ctx context.Context, model string, candidates []snapshot.RouteTarget) (snapshot.RouteTarget, error)
}

type WeightedRR struct {
	Book Book
}

func (s WeightedRR) Select(ctx context.Context, model string, candidates []snapshot.RouteTarget) (snapshot.RouteTarget, error) {
	if len(candidates) == 0 {
		return snapshot.RouteTarget{}, ErrNoHealthy
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	list := append([]snapshot.RouteTarget(nil), candidates...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].ChannelID < list[j].ChannelID })
	total := 0
	for i := range list {
		list[i].Weight = normalizeWeight(list[i].Weight)
		total += list[i].Weight
	}
	if total <= 0 {
		return list[0], nil
	}
	n := int64(0)
	if s.Book != nil {
		n = s.Book.NextRR(ctx, model)
	}
	if n < 0 {
		n = 0
	}
	slot := n % int64(total)
	for _, t := range list {
		if slot < int64(t.Weight) {
			return t, nil
		}
		slot -= int64(t.Weight)
	}
	return list[0], nil
}

func normalizeWeight(w int) int {
	if w < 1 {
		return 1
	}
	if w > 1000 {
		return 1000
	}
	return w
}

func SelectorByName(name string, book Book) Selector {
	switch NormalizeSelector(name) {
	case SelectorLeastConn:
		return LeastConn{Book: book}
	case SelectorLowestLatency:
		return LowestLatency{Book: book}
	case SelectorCost:
		return Cost{Book: book}
	case SelectorWeightedRR:
		return WeightedRR{Book: book}
	default:
		return WeightedRR{Book: book}
	}
}

func IsNoHealthy(err error) bool {
	return errors.Is(err, ErrNoHealthy)
}

func IsNoMapping(err error) bool {
	return errors.Is(err, ErrNoMapping)
}
