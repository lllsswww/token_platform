package routing

import (
	"context"
	"time"

	"token_system/internal/snapshot"
)

type Picker struct {
	Book          Book
	Selector      Selector
	SelectorName  string
	FailThreshold int
	Defaults      BreakerPolicy
}

func NewPicker(book Book, selectorName string, failThreshold int, defaults BreakerPolicy) *Picker {
	if failThreshold < 1 {
		failThreshold = 3
	}
	if defaults.MinRequests < 1 {
		defaults = DefaultBreaker()
	}
	return &Picker{
		Book:          book,
		Selector:      SelectorByName(selectorName, book),
		SelectorName:  NormalizeSelector(selectorName),
		FailThreshold: failThreshold,
		Defaults:      defaults,
	}
}

func (p *Picker) Pick(ctx context.Context, snap *snapshot.Snapshot, publicModel string) (snapshot.RouteTarget, error) {
	list := snap.Visible(publicModel, TenantID(ctx))
	if len(list) == 0 {
		return snapshot.RouteTarget{}, ErrNoMapping
	}
	healthy := make([]snapshot.RouteTarget, 0, len(list))
	for _, t := range list {
		if !p.channelHealthy(ctx, t.ChannelID) {
			continue
		}
		if !p.breakerAllows(ctx, t) {
			continue
		}
		healthy = append(healthy, t)
	}
	if len(healthy) == 0 {
		return snapshot.RouteTarget{}, ErrNoHealthy
	}
	name := SelectorWeightedRR
	if p != nil && p.SelectorName != "" {
		name = p.SelectorName
	}
	sel := p.Selector
	if snap != nil && snap.RouteSelector != "" {
		name = NormalizeSelector(snap.RouteSelector)
		sel = SelectorByName(name, p.Book)
	}
	if sel == nil {
		sel = WeightedRR{Book: p.Book}
		name = SelectorWeightedRR
	}
	got, err := sel.Select(ctx, publicModel, healthy)
	if err == nil && p != nil && p.Book != nil {
		p.Book.NoteHit(ctx, name, got.ChannelID)
	}
	return got, err
}

func (p *Picker) Observe(ctx context.Context, target snapshot.RouteTarget, status int) {
	if p == nil || p.Book == nil || target.ChannelID <= 0 {
		return
	}
	success := status >= 200 && status < 500
	p.Book.RecordResult(ctx, target.ChannelID, success, ParseBreakerPolicy(target.BreakerPolicy, p.Defaults))
}

func (p *Picker) channelHealthy(ctx context.Context, channelID int64) bool {
	if p == nil || p.Book == nil {
		return true
	}
	pr, ok := p.Book.ProbeOf(ctx, channelID)
	if !ok {
		return true
	}
	if pr.OK {
		return true
	}
	return pr.ConsecutiveFails < p.FailThreshold
}

func (p *Picker) breakerAllows(ctx context.Context, t snapshot.RouteTarget) bool {
	if p == nil || p.Book == nil {
		return true
	}
	st := p.Book.BreakerOf(ctx, t.ChannelID)
	now := time.Now()
	switch st.Effective(now) {
	case BreakerOpen:
		return false
	case BreakerHalf:
		pol := ParseBreakerPolicy(t.BreakerPolicy, p.Defaults)
		return p.Book.TryHalfOpen(ctx, t.ChannelID, pol.HalfOpenMax, time.Duration(pol.OpenSeconds)*time.Second)
	default:
		return true
	}
}
