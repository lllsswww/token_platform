package routing

import (
	"context"
	"time"
)

type Probe struct {
	ChannelID        int64     `json:"channel_id"`
	OK               bool      `json:"ok"`
	At               time.Time `json:"at"`
	LatencyMs        int64     `json:"latency_ms"`
	Error            string    `json:"error,omitempty"`
	StatusCode       int       `json:"status_code,omitempty"`
	ConsecutiveFails int       `json:"consecutive_fails"`
	URL              string    `json:"url,omitempty"`
}

const (
	BreakerClosed = "closed"
	BreakerOpen   = "open"
	BreakerHalf   = "half"
)

type BreakerState struct {
	State  string    `json:"state"`
	Until  time.Time `json:"until,omitempty"`
	Reason string    `json:"reason,omitempty"`
}

func (s BreakerState) Effective(now time.Time) string {
	if s.State == "" {
		return BreakerClosed
	}
	if s.State == BreakerOpen && !s.Until.IsZero() && !now.Before(s.Until) {
		return BreakerHalf
	}
	return s.State
}

type Book interface {
	ProbeOf(ctx context.Context, channelID int64) (Probe, bool)
	SetProbe(ctx context.Context, p Probe) error
	SetHealthyIDs(ctx context.Context, model string, ids []int64, ttl time.Duration) error
	BreakerOf(ctx context.Context, channelID int64) BreakerState
	TryHalfOpen(ctx context.Context, channelID int64, max int, openFor time.Duration) bool
	RecordResult(ctx context.Context, channelID int64, success bool, pol BreakerPolicy)
	NextRR(ctx context.Context, model string) int64
	Enter(ctx context.Context, channelID int64)
	Leave(ctx context.Context, channelID int64, latencyMs int64)
	// ReserveLeast increments the lowest in-flight candidate before returning its index.
	// The caller must Leave that channel when the request finishes.
	ReserveLeast(ctx context.Context, channelIDs []int64) (int, bool)
	Inflight(ctx context.Context, channelID int64) int64
	RecordLatency(ctx context.Context, channelID int64, latencyMs int64)
	// SeedLatency records a probe sample only when no request sample exists yet.
	SeedLatency(ctx context.Context, channelID int64, latencyMs int64)
	LatencyMS(ctx context.Context, channelID int64) (int64, bool)
	NoteHit(ctx context.Context, selector string, channelID int64)
	HitCounts(ctx context.Context) map[string]map[int64]int64
}
