package holder

import (
	"sync"

	"token_system/internal/snapshot"
)

// Holder keeps an atomic copy of the config snapshot. Hot path is read-only.
type Holder struct {
	mu   sync.RWMutex
	snap *snapshot.Snapshot
}

func New() *Holder {
	empty := snapshot.Empty()
	return &Holder{snap: &empty}
}

func (h *Holder) Get() *snapshot.Snapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.snap == nil {
		empty := snapshot.Empty()
		return &empty
	}
	return h.snap
}

func (h *Holder) Swap(s snapshot.Snapshot) {
	if s.Routes == nil {
		s.Routes = map[string][]snapshot.RouteTarget{}
	}
	if s.RateLimits == nil {
		s.RateLimits = []snapshot.RateLimitRule{}
	}
	if s.Quotas == nil {
		s.Quotas = []snapshot.QuotaRule{}
	}
	cp := s
	h.mu.Lock()
	h.snap = &cp
	h.mu.Unlock()
}
