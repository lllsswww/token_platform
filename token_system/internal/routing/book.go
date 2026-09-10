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
}
