package routing

import (
	"context"
	"sort"
	"sync"
	"time"
)

type MemoryBook struct {
	mu       sync.Mutex
	probes   map[int64]Probe
	breakers map[int64]BreakerState
	stats    map[int64]winStat
	half     map[int64]int
	rr       map[string]int64
	healthy  map[string][]int64
	inflight map[int64]int64
	ewma     map[int64]int64
	ewmaSet  map[int64]bool
	hits     map[string]map[int64]int64
}

type winStat struct {
	Req    int
	Fail   int
	Expire time.Time
}

func NewMemoryBook() *MemoryBook {
	return &MemoryBook{
		probes:   map[int64]Probe{},
		breakers: map[int64]BreakerState{},
		stats:    map[int64]winStat{},
		half:     map[int64]int{},
		rr:       map[string]int64{},
		healthy:  map[string][]int64{},
		inflight: map[int64]int64{},
		ewma:     map[int64]int64{},
		ewmaSet:  map[int64]bool{},
		hits:     map[string]map[int64]int64{},
	}
}

func (b *MemoryBook) ProbeOf(_ context.Context, channelID int64) (Probe, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.probes[channelID]
	return p, ok
}

func (b *MemoryBook) SetProbe(_ context.Context, p Probe) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probes[p.ChannelID] = p
	return nil
}

func (b *MemoryBook) SetHealthyIDs(_ context.Context, model string, ids []int64, _ time.Duration) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cp := append([]int64(nil), ids...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	b.healthy[model] = cp
	return nil
}

func (b *MemoryBook) BreakerOf(_ context.Context, channelID int64) BreakerState {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.breakers[channelID]
}

func (b *MemoryBook) TryHalfOpen(_ context.Context, channelID int64, max int, openFor time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.breakers[channelID]
	now := time.Now()
	eff := st.Effective(now)
	if eff != BreakerHalf {
		return false
	}
	if st.State == BreakerOpen {
		b.breakers[channelID] = BreakerState{State: BreakerHalf, Until: now.Add(openFor)}
		b.half[channelID] = 0
	}
	n := b.half[channelID] + 1
	if n > max {
		return false
	}
	b.half[channelID] = n
	return true
}

func (b *MemoryBook) RecordResult(_ context.Context, channelID int64, success bool, pol BreakerPolicy) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	st := b.breakers[channelID]
	eff := st.Effective(now)
	if eff == BreakerHalf {
		if success {
			b.breakers[channelID] = BreakerState{State: BreakerClosed}
			delete(b.stats, channelID)
			delete(b.half, channelID)
			return
		}
		until := now.Add(time.Duration(pol.OpenSeconds) * time.Second)
		b.breakers[channelID] = BreakerState{State: BreakerOpen, Until: until, Reason: "half-open probe failed"}
		delete(b.half, channelID)
		return
	}
	if eff == BreakerOpen {
		return
	}
	win := b.stats[channelID]
	if win.Expire.Before(now) {
		win = winStat{}
	}
	if win.Expire.IsZero() {
		win.Expire = now.Add(time.Duration(pol.WindowSeconds) * time.Second)
	}
	win.Req++
	if !success {
		win.Fail++
	}
	b.stats[channelID] = win
	if win.Req >= pol.MinRequests {
		rate := float64(win.Fail) / float64(win.Req)
		if rate >= pol.FailRate {
			until := now.Add(time.Duration(pol.OpenSeconds) * time.Second)
			b.breakers[channelID] = BreakerState{State: BreakerOpen, Until: until, Reason: "failure rate exceeded"}
			delete(b.stats, channelID)
			delete(b.half, channelID)
		}
	}
}

func (b *MemoryBook) NextRR(_ context.Context, model string) int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rr[model]++
	return b.rr[model]
}

func (b *MemoryBook) HealthyIDs(model string) []int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]int64(nil), b.healthy[model]...)
}

func (b *MemoryBook) ReserveLeast(_ context.Context, channelIDs []int64) (int, bool) {
	if b == nil || len(channelIDs) == 0 {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	best := 0
	bestN := b.inflight[channelIDs[0]]
	if bestN < 0 {
		bestN = 0
	}
	for i := 1; i < len(channelIDs); i++ {
		n := b.inflight[channelIDs[i]]
		if n < 0 {
			n = 0
		}
		if n < bestN || (n == bestN && channelIDs[i] < channelIDs[best]) {
			best = i
			bestN = n
		}
	}
	b.inflight[channelIDs[best]]++
	return best, true
}

func (b *MemoryBook) SeedLatency(_ context.Context, channelID int64, latencyMs int64) {
	if b == nil || channelID <= 0 || latencyMs < 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ewmaSet[channelID] {
		return
	}
	b.ewma[channelID] = latencyMs
	b.ewmaSet[channelID] = true
}

func (b *MemoryBook) Enter(_ context.Context, channelID int64) {
	if b == nil || channelID <= 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inflight[channelID]++
}

func (b *MemoryBook) Leave(ctx context.Context, channelID int64, latencyMs int64) {
	if b == nil || channelID <= 0 {
		return
	}
	b.mu.Lock()
	n := b.inflight[channelID] - 1
	if n < 0 {
		n = 0
	}
	b.inflight[channelID] = n
	b.mu.Unlock()
	if latencyMs >= 0 {
		b.RecordLatency(ctx, channelID, latencyMs)
	}
}

func (b *MemoryBook) Inflight(_ context.Context, channelID int64) int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	n := b.inflight[channelID]
	if n < 0 {
		return 0
	}
	return n
}

func (b *MemoryBook) RecordLatency(_ context.Context, channelID int64, latencyMs int64) {
	if b == nil || channelID <= 0 || latencyMs < 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	prev, ok := b.ewma[channelID]
	b.ewma[channelID] = blendEWMA(prev, ok && b.ewmaSet[channelID], latencyMs)
	b.ewmaSet[channelID] = true
}

func (b *MemoryBook) LatencyMS(_ context.Context, channelID int64) (int64, bool) {
	if b == nil {
		return 0, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.ewmaSet[channelID] {
		return 0, false
	}
	return b.ewma[channelID], true
}

func (b *MemoryBook) NoteHit(_ context.Context, selector string, channelID int64) {
	if b == nil || channelID <= 0 {
		return
	}
	name := NormalizeSelector(selector)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hits[name] == nil {
		b.hits[name] = map[int64]int64{}
	}
	b.hits[name][channelID]++
}

func (b *MemoryBook) HitCounts(_ context.Context) map[string]map[int64]int64 {
	if b == nil {
		return map[string]map[int64]int64{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]map[int64]int64{}
	for name, rows := range b.hits {
		cp := map[int64]int64{}
		for id, n := range rows {
			cp[id] = n
		}
		out[name] = cp
	}
	return out
}
