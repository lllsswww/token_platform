package main

import (
	"context"
	"log"
	"strconv"

	"token_system/internal/admission"
	"token_system/internal/notify"
	"token_system/internal/observe"

	"github.com/redis/go-redis/v9"
)

// publishQuotaNotices turns the in-memory quota callback into an ops alert and a redis mark.
// It never calls a chat channel. A full queue is dropped in TrySendQuota before this runs.
func publishQuotaNotices(ctx context.Context, warns <-chan admission.QuotaWarn, rdb *redis.Client, alerts *observe.Alerts) {
	admission.DrainQuotaWarns(ctx, warns, func(w admission.QuotaWarn) {
		sev := "yellow"
		if w.Pct >= 90 {
			sev = "red"
		}
		if alerts != nil {
			alerts.Put(context.Background(), observe.Alert{
				ID:       "quota:" + w.Scope + ":" + strconv.FormatInt(w.ScopeID, 10) + ":" + strconv.Itoa(w.Pct),
				Severity: sev,
				Title:    "配额达到 " + strconv.Itoa(w.Pct) + "%",
				Detail:   w.Scope + " 已用 " + strconv.FormatInt(w.Used, 10) + "/" + strconv.FormatInt(w.Limit, 10),
				Source:   "gateway",
			})
		}
		ev, ok := notify.FromQuota(notify.QuotaFact{
			Scope: w.Scope, ScopeID: w.ScopeID, TenantID: w.TenantID,
			Period: w.Period, Used: w.Used, Limit: w.Limit, Pct: w.Pct,
		})
		if !ok {
			return
		}
		if err := notify.PushIngress(context.Background(), rdb, ev); err != nil {
			log.Printf("notify ingress: %v", err)
		}
	})
}
