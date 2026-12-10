package observe

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Alert struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // red | yellow
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Source   string `json:"source"`
	Since    string `json:"since"`
	Until    string `json:"until,omitempty"`
	// Link is the console route that shows the cause; Runbook is one line of
	// what to do about it. Both are optional so alerts written by the gateway
	// and other producers stay valid.
	Link    string `json:"link,omitempty"`
	Runbook string `json:"runbook,omitempty"`
	// FirstSeen, Count and SilenceUntil come from the persisted alert_state row
	// (batch 6B). They stay empty when the process has not recorded this id yet,
	// so older producers and a database without the table keep the old shape.
	FirstSeen    string `json:"first_seen,omitempty"`
	Count        int    `json:"count,omitempty"`
	SilenceUntil string `json:"silence_until,omitempty"`
}

type Alerts struct {
	RDB *redis.Client
}

func (a *Alerts) Put(ctx context.Context, item Alert) {
	if a == nil || a.RDB == nil || item.ID == "" {
		return
	}
	if item.Since == "" {
		item.Since = time.Now().UTC().Format(time.RFC3339)
	}
	if item.Until == "" {
		item.Until = time.Now().UTC().Add(AlertTTL).Format(time.RFC3339)
	}
	c, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	if raw, err := a.RDB.HGet(c, KeyAlerts, item.ID).Result(); err == nil {
		item.Since = keepAlertSince(raw, item.Since)
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return
	}
	_ = a.RDB.HSet(c, KeyAlerts, item.ID, raw).Err()
}

// keepAlertSince retains the first time an alert id was stored. A later Put
// refreshes the body and the deadline, not the start.
func keepAlertSince(existing, proposed string) string {
	var prev Alert
	if json.Unmarshal([]byte(existing), &prev) == nil && strings.TrimSpace(prev.Since) != "" {
		return prev.Since
	}
	return proposed
}

func (a *Alerts) Drop(ctx context.Context, id string) {
	if a == nil || a.RDB == nil || id == "" {
		return
	}
	c, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	_ = a.RDB.HDel(c, KeyAlerts, id).Err()
}

func (a *Alerts) List(ctx context.Context) []Alert {
	if a == nil || a.RDB == nil {
		return []Alert{}
	}
	c, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	m, err := a.RDB.HGetAll(c, KeyAlerts).Result()
	if err != nil {
		return []Alert{}
	}
	now := time.Now().UTC()
	out := make([]Alert, 0, len(m))
	stale := make([]string, 0)
	for id, raw := range m {
		var item Alert
		if json.Unmarshal([]byte(raw), &item) != nil {
			stale = append(stale, id)
			continue
		}
		if item.Until != "" {
			until, err := time.Parse(time.RFC3339, item.Until)
			if err == nil && now.After(until) {
				stale = append(stale, id)
				continue
			}
		}
		out = append(out, item)
	}
	if len(stale) > 0 {
		_ = a.RDB.HDel(c, KeyAlerts, stale...).Err()
	}
	return out
}

func (a *Alerts) ReplaceOwned(ctx context.Context, owner string, items []Alert) {
	current := a.List(ctx)
	keep := map[string]struct{}{}
	for _, item := range items {
		item.Source = owner
		a.Put(ctx, item)
		keep[item.ID] = struct{}{}
	}
	for _, old := range current {
		if old.Source != owner {
			continue
		}
		if _, ok := keep[old.ID]; !ok {
			a.Drop(ctx, old.ID)
		}
	}
}
