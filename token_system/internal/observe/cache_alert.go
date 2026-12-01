package observe

import (
	"context"
	"time"
)

const (
	ResponseCacheAlertID        = "response_cache:redis"
	ResponseCacheAlertWindow    = 5 * time.Minute
	ResponseCacheAlertThreshold = int64(10)
)

// ResponseCacheWindow tracks the increase of a cumulative counter.
// Alert is true when the increase over the window is at least the threshold.
type ResponseCacheWindow struct {
	samples []cacheSample
	firing  bool
}

type cacheSample struct {
	at time.Time
	n  int64
}

// Observe records the current total and reports whether the alert should be firing.
func (w *ResponseCacheWindow) Observe(now time.Time, total int64) bool {
	if w == nil {
		return false
	}
	w.samples = append(w.samples, cacheSample{at: now, n: total})
	cutoff := now.Add(-ResponseCacheAlertWindow)
	base := 0
	for i := 0; i < len(w.samples); i++ {
		if !w.samples[i].at.Before(cutoff) {
			break
		}
		base = i
	}
	w.samples = w.samples[base:]
	delta := total - w.samples[0].n
	w.firing = delta >= ResponseCacheAlertThreshold
	return w.firing
}

// WatchResponseCacheAlert raises response_cache:redis when Redis errors climb by 10 in 5 minutes.
// The alert means the saving has stopped. Requests still follow the normal path.
func WatchResponseCacheAlert(ctx context.Context, reg *Registry, alerts *Alerts) {
	if reg == nil {
		return
	}
	var win ResponseCacheWindow
	raised := false
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			firing := win.Observe(time.Now(), reg.ResponseCacheErrors())
			if alerts == nil {
				continue
			}
			if firing {
				raised = true
				alerts.Put(ctx, Alert{
					ID:       ResponseCacheAlertID,
					Severity: "yellow",
					Title:    "响应缓存 Redis 失败",
					Detail:   "5 分钟内缓存读写错误达到 10 次，节省已经中断，请求仍按原链路成功",
					Source:   "gateway",
					Runbook:  "持续升高时把 RESPONSE_CACHE 设回 off，再滚动重启网关。",
				})
				continue
			}
			if raised {
				raised = false
				alerts.Drop(ctx, ResponseCacheAlertID)
			}
		}
	}
}
