package routing

import (
	"encoding/json"
	"strings"
)

const (
	SelectorWeightedRR    = "weighted_rr"
	SelectorLeastConn     = "least_conn"
	SelectorLowestLatency = "lowest_latency"
	SelectorCost          = "cost"
)

func SelectorNames() []string {
	return []string{SelectorWeightedRR, SelectorLeastConn, SelectorLowestLatency, SelectorCost}
}

type BreakerPolicy struct {
	FailRate      float64 `json:"fail_rate"`
	MinRequests   int     `json:"min_requests"`
	OpenSeconds   int     `json:"open_seconds"`
	HalfOpenMax   int     `json:"half_open_max"`
	WindowSeconds int     `json:"window_seconds"`
}

func DefaultBreaker() BreakerPolicy {
	return BreakerPolicy{
		FailRate:      0.5,
		MinRequests:   5,
		OpenSeconds:   30,
		HalfOpenMax:   1,
		WindowSeconds: 30,
	}
}

func ParseBreakerPolicy(raw json.RawMessage, fallback BreakerPolicy) BreakerPolicy {
	out := fallback
	if out.FailRate <= 0 || out.FailRate > 1 {
		out.FailRate = 0.5
	}
	if out.MinRequests < 1 {
		out.MinRequests = 5
	}
	if out.OpenSeconds < 1 {
		out.OpenSeconds = 30
	}
	if out.HalfOpenMax < 1 {
		out.HalfOpenMax = 1
	}
	if out.WindowSeconds < 1 {
		out.WindowSeconds = 30
	}
	if len(raw) == 0 || string(raw) == "null" {
		return out
	}
	var in BreakerPolicy
	if err := json.Unmarshal(raw, &in); err != nil {
		return out
	}
	if in.FailRate > 0 && in.FailRate <= 1 {
		out.FailRate = in.FailRate
	}
	if in.MinRequests > 0 {
		out.MinRequests = in.MinRequests
	}
	if in.OpenSeconds > 0 {
		out.OpenSeconds = in.OpenSeconds
	}
	if in.HalfOpenMax > 0 {
		out.HalfOpenMax = in.HalfOpenMax
	}
	if in.WindowSeconds > 0 {
		out.WindowSeconds = in.WindowSeconds
	}
	return out
}

func NormalizeSelector(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case SelectorWeightedRR, "weighted", "wr", "wrr":
		return SelectorWeightedRR
	case SelectorLeastConn, "least-conn", "leastconn", "lc":
		return SelectorLeastConn
	case SelectorLowestLatency, "lowest-latency", "latency", "ewma":
		return SelectorLowestLatency
	case SelectorCost, "lowest_cost", "lowest-cost":
		return SelectorCost
	default:
		return SelectorWeightedRR
	}
}
