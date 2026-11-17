//go:build live

package controlplane

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (internal/testdb makes a database of its own):
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13330)/rx?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/controlplane -run ExportRangeLive -v
//
// The CSV export asks the tenant and audit lists for a creation-time window.
// The rows sit at exact boundaries: [from, to) must include the instant of
// `from`, exclude the instant of `to`, and a plain date as `to` must cover that
// whole local day.
func TestExportRangeLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}

	day := time.Date(2026, 10, 10, 0, 0, 0, 0, time.Local)
	at := []struct {
		tag string
		t   time.Time
	}{
		{"1-before", day.Add(-time.Second)},             // 10-09 23:59:59
		{"2-start", day},                                // 10-10 00:00:00 (inclusive)
		{"3-noon", day.Add(12 * time.Hour)},             // 10-10 12:00:00
		{"4-late", day.Add(24*time.Hour - time.Second)}, // 10-10 23:59:59
		{"5-next", day.Add(24 * time.Hour)},             // 10-11 00:00:00 (exclusive upper bound of 10-10)
		{"6-later", day.Add(72 * time.Hour)},            // 10-13
	}
	for _, a := range at {
		id, err := st.CreateTenant(store.Tenant{Name: "rx-t-" + a.tag, Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`UPDATE tenant SET created_at = ? WHERE id = ?`, a.t, id); err != nil {
			t.Fatal(err)
		}
		if err := st.AppendAudit(store.AuditRow{ActorUserID: 1, Action: "rx.export", TargetType: "tenant", TargetID: a.tag, Result: "ok"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB.Exec(`UPDATE admin_audit SET created_at = ? WHERE action = 'rx.export' AND target_id = ?`, a.t, a.tag); err != nil {
			t.Fatal(err)
		}
	}

	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"tenant.read", "audit.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    st,
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")

	tags := func(path, key string) []string {
		t.Helper()
		w := doJSON(r, http.MethodGet, path, "", cks)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		var body struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(body.Items))
		for _, it := range body.Items {
			v := fmt.Sprint(it[key])
			if key == "name" {
				v = v[len("rx-t-"):]
			}
			out = append(out, v)
		}
		sort.Strings(out)
		if body.Total != len(out) {
			t.Fatalf("GET %s: total %d but %d rows", path, body.Total, len(out))
		}
		return out
	}

	iso := func(x time.Time) string { return x.UTC().Format(time.RFC3339) }
	cases := []struct {
		name string
		qs   string
		want []string
	}{
		{"no window", "", []string{"1-before", "2-start", "3-noon", "4-late", "5-next", "6-later"}},
		{"one whole day by date", "&from=2026-10-10&to=2026-10-10", []string{"2-start", "3-noon", "4-late"}},
		{"from the day on", "&from=2026-10-10", []string{"2-start", "3-noon", "4-late", "5-next", "6-later"}},
		{"up to the day", "&to=2026-10-10", []string{"1-before", "2-start", "3-noon", "4-late"}},
		{"two days by date", "&from=2026-10-10&to=2026-10-11", []string{"2-start", "3-noon", "4-late", "5-next"}},
		{"rfc3339 half open", "&from=" + iso(day) + "&to=" + iso(day.Add(24*time.Hour)), []string{"2-start", "3-noon", "4-late"}},
		{"from instant is inclusive", "&from=" + iso(day.Add(12*time.Hour)) + "&to=" + iso(day.Add(13*time.Hour)), []string{"3-noon"}},
		{"to instant is exclusive", "&from=" + iso(day) + "&to=" + iso(day.Add(12*time.Hour)), []string{"2-start"}},
		{"empty result", "&from=2026-01-01&to=2026-01-02", []string{}},
	}
	for _, c := range cases {
		gotT := tags("/api/v1/tenants?page=1&page_size=100&q=rx-t-"+c.qs, "name")
		if !reflect.DeepEqual(gotT, c.want) {
			t.Fatalf("tenants %s: got %v, want %v", c.name, gotT, c.want)
		}
		gotA := tags("/api/v1/audit?page=1&page_size=100&action=rx.export"+c.qs, "target_id")
		if !reflect.DeepEqual(gotA, c.want) {
			t.Fatalf("audit %s: got %v, want %v", c.name, gotA, c.want)
		}
	}

	// the window narrows the total, so a client can page through exactly the window
	w := doJSON(r, http.MethodGet, "/api/v1/tenants?page=2&page_size=2&q=rx-t-&from=2026-10-10&to=2026-10-11", "", cks)
	var pg struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &pg)
	if pg.Total != 4 || len(pg.Items) != 2 {
		t.Fatalf("page 2 of a 4-row window with size 2: total %d, %d rows", pg.Total, len(pg.Items))
	}

	// a tenant-scoped session still sees only its own tenant, window or not
	var firstID int64
	_ = st.DB.QueryRow(`SELECT id FROM tenant WHERE name = 'rx-t-3-noon'`).Scan(&firstID)
	scoped := auth.Identity{
		User:         auth.UserInfo{ID: 2, Name: "acme", EmailStatus: "verified"},
		Roles:        []string{"tenant_admin"},
		Capabilities: []string{"tenant.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &firstID},
	}
	s2 := &Server{
		Auth:     &stubAuth{name: "acme", password: "secret1", ident: scoped},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    st,
	}
	r2 := s2.Engine()
	cks2 := loginEntry(t, r2, "acme", "secret1", "portal")
	w = doJSON(r2, http.MethodGet, "/api/v1/tenants?page=1&page_size=100&from=2026-01-01&to=2027-01-01", "", cks2)
	_ = json.Unmarshal(w.Body.Bytes(), &pg)
	if w.Code != http.StatusOK || pg.Total != 1 || len(pg.Items) != 1 || fmt.Sprint(pg.Items[0]["id"]) != fmt.Sprint(firstID) {
		t.Fatalf("scoped session: %d total %d items %v", w.Code, pg.Total, pg.Items)
	}
}
