package controlplane

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"token_system/internal/observe"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// alert_state (batch 6B).
//
// liveAlerts is computed from scratch on every evaluation, so it cannot remember
// when an alert started. This file keeps one row per alert id: the second time
// the same id is firing, Count goes up and FirstSeen stays. A recovered alert
// that fires again is a new episode (Count returns to 1, FirstSeen moves) on
// the same row, not a second row.
//
// Notification is one log line per episode, and again after alertNotifyRepeat
// while the alert is still firing. The default repeat is 0, so an episode pages
// once. SilenceUntil suppresses that page; the alert stays on the list.

const alertIDMaxRunes = 512

const alertSilenceMaxHours = 168

type alertStateDB interface {
	LoadAlertStates(ctx context.Context) (map[string]store.AlertState, error)
	SaveAlertStates(ctx context.Context, rows []store.AlertState) error
	SetAlertSilence(ctx context.Context, id string, until time.Time, clear bool) error
}

type alertNotice struct {
	alert observe.Alert
	row   store.AlertState
}

func (s *Server) alertDB() alertStateDB {
	if s == nil {
		return nil
	}
	if s.alertStates != nil {
		return s.alertStates
	}
	if s.Store == nil || s.Store.DB == nil {
		return nil
	}
	return s.Store
}

// advanceAlerts folds one evaluation into the stored rows.
// prev is keyed by alert id. changed is what the caller must write back.
// notices are the pages that are not silenced.
func advanceAlerts(prev map[string]store.AlertState, firing []observe.Alert, now time.Time, repeat time.Duration) (changed []store.AlertState, notices []alertNotice) {
	now = now.UTC().Truncate(time.Millisecond)
	seen := map[string]struct{}{}
	for _, a := range firing {
		if !validAlertID(a.ID) {
			continue
		}
		if _, dup := seen[a.ID]; dup {
			continue
		}
		seen[a.ID] = struct{}{}
		old, ok := prev[a.ID]
		next, notify := stepAlert(old, ok, a, now, repeat)
		changed = append(changed, next)
		if notify {
			notices = append(notices, alertNotice{alert: a, row: next})
		}
	}
	recovered := make([]string, 0)
	for id, row := range prev {
		if !row.Firing {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		recovered = append(recovered, id)
	}
	sort.Strings(recovered)
	for _, id := range recovered {
		row := prev[id]
		row.Firing = false
		changed = append(changed, row)
	}
	return changed, notices
}

func stepAlert(old store.AlertState, has bool, a observe.Alert, now time.Time, repeat time.Duration) (store.AlertState, bool) {
	silenced := has && !old.SilenceUntil.IsZero() && now.Before(old.SilenceUntil)
	next := store.AlertState{
		AlertID:      a.ID,
		Source:       a.Source,
		SilenceUntil: old.SilenceUntil,
		Firing:       true,
		LastSeen:     now,
	}
	if !has || !old.Firing {
		next.FirstSeen = now
		next.Count = 1
	} else {
		next.FirstSeen = old.FirstSeen
		if next.FirstSeen.IsZero() {
			next.FirstSeen = now
		}
		next.Count = old.Count + 1
		if next.Count < 1 {
			next.Count = 1
		}
		next.Notified = old.Notified
		next.LastNotified = old.LastNotified
	}
	if silenced {
		return next, false
	}
	due := !next.Notified
	if !due && repeat > 0 && (next.LastNotified.IsZero() || !now.Before(next.LastNotified.Add(repeat))) {
		due = true
	}
	if !due {
		return next, false
	}
	next.Notified = true
	next.LastNotified = now
	return next, true
}

func validAlertID(id string) bool {
	if id == "" || id != strings.TrimSpace(id) {
		return false
	}
	if utf8.RuneCountInString(id) > alertIDMaxRunes {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

// syncAlertState writes this evaluation and pages whatever is not silenced.
// The returned slice is firing with first_seen, count and silence_until filled
// from the rows just saved. A store error leaves firing unchanged and pages nothing.
func (s *Server) syncAlertState(ctx context.Context, firing []observe.Alert) []observe.Alert {
	db := s.alertDB()
	if db == nil {
		return firing
	}
	s.alertMu.Lock()
	defer s.alertMu.Unlock()
	prev, err := db.LoadAlertStates(ctx)
	if err != nil {
		log.Printf("alert state load: %v", err)
		return firing
	}
	if prev == nil {
		prev = map[string]store.AlertState{}
	}
	changed, notices := advanceAlerts(prev, firing, s.now(), s.alertNotifyRepeat)
	if len(changed) > 0 {
		if err := db.SaveAlertStates(ctx, changed); err != nil {
			log.Printf("alert state save: %v", err)
			return firing
		}
	}
	for _, row := range changed {
		prev[row.AlertID] = row
	}
	for _, n := range notices {
		s.notifyAlert(n.alert, n.row)
	}
	return decorateAlerts(firing, prev)
}

func (s *Server) notifyAlert(a observe.Alert, row store.AlertState) {
	if s.alertNotify != nil {
		s.alertNotify(a, row)
		return
	}
	log.Printf("alert notify: id=%s severity=%s count=%d first_seen=%s title=%s",
		a.ID, a.Severity, row.Count, row.FirstSeen.UTC().Format(time.RFC3339), a.Title)
}

func (s *Server) decorateAlertsFromDB(ctx context.Context, items []observe.Alert) []observe.Alert {
	db := s.alertDB()
	if db == nil || len(items) == 0 {
		return items
	}
	rows, err := db.LoadAlertStates(ctx)
	if err != nil {
		log.Printf("alert state load: %v", err)
		return items
	}
	return decorateAlerts(items, rows)
}

func decorateAlerts(items []observe.Alert, rows map[string]store.AlertState) []observe.Alert {
	if len(rows) == 0 {
		return items
	}
	out := make([]observe.Alert, len(items))
	for i, a := range items {
		row, ok := rows[a.ID]
		if ok && row.Count > 0 && !row.FirstSeen.IsZero() {
			a.FirstSeen = row.FirstSeen.UTC().Format(time.RFC3339)
			a.Count = row.Count
		}
		if ok && !row.SilenceUntil.IsZero() {
			a.SilenceUntil = row.SilenceUntil.UTC().Format(time.RFC3339)
		}
		out[i] = a
	}
	return out
}

func (s *Server) silenceAlert(c *gin.Context) {
	db := s.alertDB()
	if db == nil {
		failCode(c, http.StatusServiceUnavailable, "告警状态暂时写不进去", "ALERT_STATE_UNAVAILABLE")
		return
	}
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	var body struct {
		ID    string `json:"id"`
		Hours *int   `json:"hours"`
	}
	if err := dec.Decode(&body); err != nil {
		failCode(c, http.StatusBadRequest, "请求不正确", "ALERT_SILENCE_INVALID")
		return
	}
	id := body.ID
	if !validAlertID(id) {
		failCode(c, http.StatusBadRequest, "告警编号不正确", "ALERT_SILENCE_INVALID")
		return
	}
	c.Set(ctxAuditTargetID, id)
	if body.Hours == nil || *body.Hours < 0 || *body.Hours > alertSilenceMaxHours {
		failCode(c, http.StatusBadRequest, "静默时长不正确，请填写 0 到 168 的整数小时", "ALERT_SILENCE_INVALID")
		return
	}
	hours := *body.Hours
	clear := hours == 0
	var until time.Time
	if !clear {
		until = s.now().UTC().Truncate(time.Millisecond).Add(time.Duration(hours) * time.Hour)
	}
	s.alertMu.Lock()
	err := db.SetAlertSilence(c.Request.Context(), id, until, clear)
	s.alertMu.Unlock()
	if err != nil {
		log.Printf("alert silence: %v", err)
		failCode(c, http.StatusServiceUnavailable, "告警状态暂时写不进去", "ALERT_STATE_UNAVAILABLE")
		return
	}
	out := gin.H{"ok": true, "id": id, "hours": hours}
	if !clear {
		out["silence_until"] = until.UTC().Format(time.RFC3339)
	}
	c.JSON(http.StatusOK, out)
}
