package controlplane

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/observe"
	"token_system/internal/store"
)

// memAlertDB is the alert_state table for tests. Two servers can share one,
// which is what a process restart looks like: the new process only has the rows.
type memAlertDB struct {
	mu   sync.Mutex
	rows map[string]store.AlertState
}

func newMemAlertDB() *memAlertDB {
	return &memAlertDB{rows: map[string]store.AlertState{}}
}

func (m *memAlertDB) LoadAlertStates(context.Context) (map[string]store.AlertState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]store.AlertState, len(m.rows))
	for id, row := range m.rows {
		out[id] = row
	}
	return out, nil
}

func (m *memAlertDB) SaveAlertStates(_ context.Context, rows []store.AlertState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, row := range rows {
		m.rows[row.AlertID] = row
	}
	return nil
}

func (m *memAlertDB) SetAlertSilence(_ context.Context, id string, until time.Time, clear bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row := m.rows[id]
	row.AlertID = id
	if clear {
		row.SilenceUntil = time.Time{}
	} else {
		row.SilenceUntil = until
	}
	m.rows[id] = row
	return nil
}

func TestAlertStateSecondSightingKeepsFirstSeenAndOneRow(t *testing.T) {
	db := newMemAlertDB()
	ctx := context.Background()
	start := time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC)
	alert := observe.Alert{ID: "mysql:down", Severity: "red", Title: "MySQL 不可用", Source: AlertSourceControlplane}
	repeat := time.Second

	prev, err := db.LoadAlertStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed, notices := advanceAlerts(prev, []observe.Alert{alert}, start, repeat)
	if len(notices) != 1 || len(changed) != 1 || changed[0].Count != 1 || !changed[0].FirstSeen.Equal(start) {
		t.Fatalf("first eval: changed=%+v notices=%d", changed, len(notices))
	}
	if err := db.SaveAlertStates(ctx, changed); err != nil {
		t.Fatal(err)
	}

	prev, err = db.LoadAlertStates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	changed, notices = advanceAlerts(prev, []observe.Alert{alert}, start.Add(time.Second), repeat)
	if len(notices) != 1 {
		t.Fatalf("repeat elapsed, the second eval must notify, got %d", len(notices))
	}
	if len(changed) != 1 || changed[0].Count != 2 || !changed[0].FirstSeen.Equal(start) {
		t.Fatalf("second sighting = %+v", changed)
	}
	if err := db.SaveAlertStates(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if n := len(mustLoad(t, db)); n != 1 {
		t.Fatalf("same alert opened %d rows", n)
	}

	// default repeat is once per episode: a second eval does not page again
	quiet, quietNotices := advanceAlerts(mustLoad(t, db), []observe.Alert{alert}, start.Add(1500*time.Millisecond), 0)
	if len(quietNotices) != 0 || quiet[0].Count != 3 || !quiet[0].FirstSeen.Equal(start) {
		t.Fatalf("zero repeat must not page again: %+v notices=%d", quiet, len(quietNotices))
	}
}

func TestAlertStateSilenceSkipsNotifyAndRestartKeepsCount(t *testing.T) {
	db := newMemAlertDB()
	ctx := context.Background()
	start := time.Date(2026, 11, 18, 2, 0, 0, 0, time.UTC)
	alert := observe.Alert{ID: "redis:down", Severity: "red", Title: "Redis 不可用", Source: AlertSourceControlplane}
	repeat := time.Second

	changed, notices := advanceAlerts(nil, []observe.Alert{alert}, start, repeat)
	if len(notices) != 1 {
		t.Fatal("first eval must notify")
	}
	if err := db.SaveAlertStates(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAlertSilence(ctx, alert.ID, start.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, db)[alert.ID]; got.Count != 1 || !got.FirstSeen.Equal(start) {
		t.Fatalf("silence rewrote the episode: %+v", got)
	}

	changed, notices = advanceAlerts(mustLoad(t, db), []observe.Alert{alert}, start.Add(2*time.Second), repeat)
	if len(notices) != 0 {
		t.Fatalf("silenced eval notified: %+v", notices)
	}
	if changed[0].Count != 2 || !changed[0].FirstSeen.Equal(start) {
		t.Fatalf("silenced sighting = %+v", changed[0])
	}
	if err := db.SaveAlertStates(ctx, changed); err != nil {
		t.Fatal(err)
	}

	// a new process has nothing but the table
	restarted := mustLoad(t, db)
	if len(restarted) != 1 {
		t.Fatalf("restart saw %d rows", len(restarted))
	}
	got := restarted[alert.ID]
	if got.Count != 2 || !got.FirstSeen.Equal(start) || !got.Firing {
		t.Fatalf("restart lost the count: %+v", got)
	}
	if !got.SilenceUntil.Equal(start.Add(time.Hour)) {
		t.Fatalf("restart lost the silence: %+v", got.SilenceUntil)
	}
}

func TestAlertStateNewEpisodeReusesTheRow(t *testing.T) {
	start := time.Date(2026, 11, 18, 4, 0, 0, 0, time.UTC)
	alert := observe.Alert{ID: "kafka:down", Source: AlertSourceControlplane}
	changed, _ := advanceAlerts(nil, []observe.Alert{alert}, start, 0)
	changed, _ = advanceAlerts(map[string]store.AlertState{alert.ID: changed[0]}, []observe.Alert{alert}, start.Add(time.Minute), 0)
	if changed[0].Count != 2 {
		t.Fatalf("count = %d", changed[0].Count)
	}
	recovered, notices := advanceAlerts(map[string]store.AlertState{alert.ID: changed[0]}, nil, start.Add(2*time.Minute), 0)
	if len(notices) != 0 || recovered[0].Firing || recovered[0].Count != 2 {
		t.Fatalf("recovery = %+v notices=%d", recovered, len(notices))
	}
	again, notices := advanceAlerts(map[string]store.AlertState{alert.ID: recovered[0]}, []observe.Alert{alert}, start.Add(3*time.Minute), 0)
	if len(again) != 1 || again[0].AlertID != alert.ID || again[0].Count != 1 || !again[0].FirstSeen.Equal(start.Add(3*time.Minute)) {
		t.Fatalf("new episode = %+v", again)
	}
	if len(notices) != 1 {
		t.Fatal("a new episode after recovery must notify")
	}
}

func TestAlertStateSilenceBeforeItFiresDoesNotNotify(t *testing.T) {
	db := newMemAlertDB()
	ctx := context.Background()
	start := time.Date(2026, 11, 18, 5, 0, 0, 0, time.UTC)
	alert := observe.Alert{ID: "breaker:open", Source: AlertSourceControlplane}
	if err := db.SetAlertSilence(ctx, alert.ID, start.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	changed, notices := advanceAlerts(mustLoad(t, db), []observe.Alert{alert}, start, time.Second)
	if len(notices) != 0 || changed[0].Count != 1 || !changed[0].FirstSeen.Equal(start) {
		t.Fatalf("pre-silenced first fire: %+v notices=%d", changed, len(notices))
	}
}

func TestSilenceEndpointAndListDecoration(t *testing.T) {
	s, get := cannedServer(t, []string{"alert.read", "alert.write"}, auth.DataScope{Type: "platform"})
	mem := newMemAlertDB()
	s.alertStates = mem
	var audited store.AuditRow
	s.auditHook = func(row store.AuditRow) { audited = row }
	when := time.Date(2026, 11, 18, 3, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return when }
	var notes []string
	s.alertNotify = func(a observe.Alert, _ store.AlertState) { notes = append(notes, a.ID) }
	s.alertNotifyRepeat = time.Second
	s.AlertRules = AlertThresholds{CapacityPct: 50}

	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	w := doJSON(r, http.MethodPost, "/api/v1/alerts/silence", `{"id":"gpu:pool:1","hours":4}`, cks)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"silence_until":"2026-11-18T07:00:00Z"`) {
		t.Fatalf("silence status=%d body=%s", w.Code, w.Body.String())
	}
	if audited.Action != "alert.silence" || audited.TargetType != "alert" || audited.TargetID != "gpu:pool:1" || audited.Result != "ok" {
		t.Fatalf("audit = %+v", audited)
	}

	s.syncAlertState(context.Background(), s.liveAlerts(context.Background()))
	for _, id := range notes {
		if id == "gpu:pool:1" {
			t.Fatal("silenced alert was notified")
		}
	}
	row := mustLoad(t, mem)["gpu:pool:1"]
	if row.Count != 1 || row.FirstSeen.IsZero() {
		t.Fatalf("first eval after silence = %+v", row)
	}

	code, body := get(http.MethodGet, "/api/v1/alerts")
	if code != http.StatusOK {
		t.Fatalf("list status %d %v", code, body)
	}
	var found map[string]any
	for _, it := range body["items"].([]any) {
		m := it.(map[string]any)
		if m["id"] == "gpu:pool:1" {
			found = m
		}
	}
	firstSeen, _ := found["first_seen"].(string)
	silenceUntil, _ := found["silence_until"].(string)
	if found == nil || found["count"] != float64(1) || firstSeen == "" || silenceUntil == "" {
		t.Fatalf("list row = %v", found)
	}

	// a second evaluation still does not notify this id, and the count survives a new reader
	later := when.Add(2 * time.Second)
	s.clock = func() time.Time { return later }
	before := len(notes)
	s.syncAlertState(context.Background(), s.liveAlerts(context.Background()))
	for _, id := range notes[before:] {
		if id == "gpu:pool:1" {
			t.Fatal("silenced alert was notified on the second eval")
		}
	}
	restarted := mustLoad(t, mem)["gpu:pool:1"]
	if restarted.Count != 2 || !restarted.FirstSeen.Equal(row.FirstSeen) {
		t.Fatalf("restart count = %+v, first was %s", restarted, row.FirstSeen)
	}

	w = doJSON(r, http.MethodPost, "/api/v1/alerts/silence", `{"id":"gpu:pool:1","hours":0}`, cks)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "silence_until") {
		t.Fatalf("clear status=%d body=%s", w.Code, w.Body.String())
	}
	if !mustLoad(t, mem)["gpu:pool:1"].SilenceUntil.IsZero() || mustLoad(t, mem)["gpu:pool:1"].Count != 2 {
		t.Fatalf("clear rewrote the row: %+v", mustLoad(t, mem)["gpu:pool:1"])
	}
}

func TestSilenceRejectsBadInputAndNonPlatform(t *testing.T) {
	s, _ := cannedServer(t, []string{"alert.write"}, auth.DataScope{Type: "platform"})
	s.alertStates = newMemAlertDB()
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	for _, body := range []string{
		`{"id":"mysql:down","hours":200}`,
		`{"id":"mysql:down"}`,
		`{"id":"has space","hours":1}`,
		`{"id":"mysql:down","hours":1,"extra":true}`,
	} {
		w := doJSON(r, http.MethodPost, "/api/v1/alerts/silence", body, cks)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "ALERT_SILENCE_INVALID") {
			t.Fatalf("body %s status=%d %s", body, w.Code, w.Body.String())
		}
	}

	readonly, _ := cannedServer(t, []string{"alert.read"}, auth.DataScope{Type: "platform"})
	readonly.alertStates = newMemAlertDB()
	rr := readonly.Engine()
	rcks := loginEntry(t, rr, "root", "secret1", "console")
	if w := doJSON(rr, http.MethodPost, "/api/v1/alerts/silence", `{"id":"mysql:down","hours":1}`, rcks); w.Code != http.StatusForbidden {
		t.Fatalf("read-only status=%d %s", w.Code, w.Body.String())
	}

	tid := int64(7)
	tenant, _ := cannedServer(t, []string{"alert.write"}, auth.DataScope{Type: "tenant", TenantID: &tid})
	tenant.alertStates = newMemAlertDB()
	tr := tenant.Engine()
	tcks := loginEntry(t, tr, "root", "secret1", "portal")
	if w := doJSON(tr, http.MethodPost, "/api/v1/alerts/silence", `{"id":"mysql:down","hours":1}`, tcks); w.Code != http.StatusForbidden {
		t.Fatalf("tenant status=%d %s", w.Code, w.Body.String())
	}
}

func mustLoad(t *testing.T, db *memAlertDB) map[string]store.AlertState {
	t.Helper()
	rows, err := db.LoadAlertStates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rows
}
