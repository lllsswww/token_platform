package routing

import "time"

type ChannelHealth struct {
	Status           string `json:"status"` // healthy | unhealthy | unknown
	Color            string `json:"color"`  // green | red | gray
	Breaker          string `json:"breaker"`
	BreakerUntil     string `json:"breaker_until,omitempty"`
	LastProbeAt      string `json:"last_probe_at,omitempty"`
	LatencyMs        int64  `json:"last_latency_ms,omitempty"`
	Error            string `json:"last_error,omitempty"`
	ProbeURL         string `json:"probe_url,omitempty"`
	ConsecutiveFails int    `json:"consecutive_fails,omitempty"`
}

func Describe(probe Probe, known bool, br BreakerState, channelStatus string) ChannelHealth {
	out := ChannelHealth{
		Status:  "unknown",
		Color:   "gray",
		Breaker: BreakerClosed,
	}
	if channelStatus == "disabled" {
		out.Status = "disabled"
		out.Color = "gray"
	}
	now := time.Now()
	if br.State != "" {
		out.Breaker = br.Effective(now)
		if !br.Until.IsZero() {
			out.BreakerUntil = br.Until.Format("2006-01-02 15:04:05")
		}
	}
	if known {
		if !probe.At.IsZero() {
			out.LastProbeAt = probe.At.Format("2006-01-02 15:04:05")
		}
		out.LatencyMs = probe.LatencyMs
		out.Error = probe.Error
		out.ProbeURL = probe.URL
		out.ConsecutiveFails = probe.ConsecutiveFails
		if probe.OK {
			out.Status = "healthy"
			out.Color = "green"
		} else {
			out.Status = "unhealthy"
			out.Color = "red"
		}
	}
	if out.Breaker == BreakerOpen {
		out.Status = "unhealthy"
		out.Color = "red"
	}
	if channelStatus == "disabled" {
		out.Status = "disabled"
		out.Color = "gray"
	}
	return out
}
