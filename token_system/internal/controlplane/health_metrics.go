package controlplane

import "token_system/internal/observe"

// gatewayRollup is what the health page and the redis-fail alert may say
// about gateway traffic. A missing or mixed window is unknown, not zero.
type gatewayRollup struct {
	Instances     []observe.Snapshot
	MetricsOK     bool
	WindowOK      bool
	WindowIdle    bool
	Requests      int64
	ErrorRate     float64
	Status429     int64
	RedisFail     int64
	QPS           float64
	P99           int64
	RateWindowSec int64
}

func rollupGatewayMetrics(snaps []observe.Snapshot, metricsOK bool) gatewayRollup {
	out := gatewayRollup{MetricsOK: metricsOK}
	if !metricsOK {
		return out
	}
	if len(snaps) == 0 {
		out.Instances = []observe.Snapshot{}
		return out
	}
	out.Instances = snaps
	windowOK := true
	var reqs, errs, r429, redisFail int64
	for _, m := range snaps {
		out.QPS += m.QPS
		if m.P99MS > out.P99 {
			out.P99 = m.P99MS
		}
		if m.RateWindowSec <= 0 {
			windowOK = false
			continue
		}
		reqs += m.WindowRequests
		errs += m.WindowErrors
		r429 += m.Window429
		redisFail += m.WindowRedisFail
		if m.RateWindowSec > out.RateWindowSec {
			out.RateWindowSec = m.RateWindowSec
		}
	}
	if !windowOK {
		out.RateWindowSec = 0
		return out
	}
	out.WindowOK = true
	out.Requests = reqs
	out.Status429 = r429
	out.RedisFail = redisFail
	out.WindowIdle = reqs == 0
	if reqs > 0 {
		out.ErrorRate = float64(errs) / float64(reqs)
	}
	return out
}

func redisFailFiring(windowOK bool, redisFail int64) bool {
	return windowOK && redisFail > 0
}
