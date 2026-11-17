//go:build live

package commerce

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (see recon_ticket_live_test.go for the DSN):
//
//	go test -tags live ./internal/commerce -run ReconTicketRangeLive -v
//
// The console's CSV export asks for a creation-time window. It is half open:
// the instant of `from` is in, the instant of `to` is out, and it combines with
// the status filter and with paging, whose total counts only the window.
func TestReconTicketRangeLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := st.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
		t.Fatal(err)
	}
	res, err := conn.ExecContext(ctx, `INSERT INTO tenant (name) VALUES ('range-co')`)
	if err != nil {
		t.Fatal(err)
	}
	tenantID, _ := res.LastInsertId()

	day := time.Date(2026, 10, 10, 0, 0, 0, 0, time.Local)
	rows := []struct {
		no     string
		status string
		at     time.Time
	}{
		{"RT-1", "open", day.Add(-time.Second)},
		{"RT-2", "open", day},
		{"RT-3", "closed", day.Add(12 * time.Hour)},
		{"RT-4", "open", day.Add(24*time.Hour - time.Second)},
		{"RT-5", "open", day.Add(24 * time.Hour)},
		{"RT-6", "closed", day.Add(72 * time.Hour)},
	}
	for _, r := range rows {
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO recon_ticket (ticket_no, bill_no, tenant_id, status, created_at) VALUES (?, ?, ?, ?, ?)`,
			r.no, "B-"+r.no, tenantID, r.status, r.at); err != nil {
			t.Fatal(err)
		}
	}

	s := NewStore(st.DB)
	list := func(f ReconTicketFilter) ([]string, int) {
		t.Helper()
		items, total, err := s.ListReconTickets(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(items))
		for _, it := range items {
			ids = append(ids, it.TicketNo)
		}
		sort.Strings(ids)
		return ids, total
	}
	check := func(name string, f ReconTicketFilter, want ...string) {
		t.Helper()
		f.PageSize = 100
		got, total := list(f)
		if want == nil {
			want = []string{}
		}
		if !reflect.DeepEqual(got, want) || total != len(want) {
			t.Fatalf("%s: got %v (total %d), want %v", name, got, total, want)
		}
	}
	check("no window", ReconTicketFilter{}, "RT-1", "RT-2", "RT-3", "RT-4", "RT-5", "RT-6")
	check("one local day", ReconTicketFilter{From: day, To: day.Add(24 * time.Hour)}, "RT-2", "RT-3", "RT-4")
	check("from only", ReconTicketFilter{From: day}, "RT-2", "RT-3", "RT-4", "RT-5", "RT-6")
	check("to only is exclusive", ReconTicketFilter{To: day.Add(24 * time.Hour)}, "RT-1", "RT-2", "RT-3", "RT-4")
	check("from instant is inclusive", ReconTicketFilter{From: day.Add(12 * time.Hour), To: day.Add(13 * time.Hour)}, "RT-3")
	check("to instant is exclusive", ReconTicketFilter{From: day, To: day.Add(12 * time.Hour)}, "RT-2")
	check("with status", ReconTicketFilter{Status: "open", From: day, To: day.Add(48 * time.Hour)}, "RT-2", "RT-4", "RT-5")
	check("with search", ReconTicketFilter{Query: "RT-3", From: day, To: day.Add(24 * time.Hour)}, "RT-3")
	check("empty", ReconTicketFilter{From: day.Add(240 * time.Hour)})

	// paging: the total is the window, pages together are the window
	var seen []string
	for page := 1; page <= 2; page++ {
		items, total, err := s.ListReconTickets(ctx, ReconTicketFilter{From: day, To: day.Add(72 * time.Hour), Page: page, PageSize: 2})
		if err != nil {
			t.Fatal(err)
		}
		if total != 4 { // RT-2..RT-5; RT-6 sits exactly at `to`
			t.Fatalf("page %d: total %d, want 4", page, total)
		}
		for _, it := range items {
			seen = append(seen, it.TicketNo)
		}
	}
	sort.Strings(seen)
	if !reflect.DeepEqual(seen, []string{"RT-2", "RT-3", "RT-4", "RT-5"}) {
		t.Fatalf("pages together: %v", seen)
	}

	// the billing HTTP handler reads RFC 3339 `from` / `to`
	h := &HTTPAPI{Svc: &Service{Store: s}}
	get := func(qs string) []string {
		t.Helper()
		w := httptest.NewRecorder()
		h.reconTickets(w, httptest.NewRequest(http.MethodGet, "/internal/v1/recon-tickets?page_size=100"+qs, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d %s", w.Code, w.Body.String())
		}
		var body struct {
			Items []struct {
				TicketNo string `json:"ticket_no"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, it := range body.Items {
			out = append(out, it.TicketNo)
		}
		sort.Strings(out)
		return out
	}
	q := fmt.Sprintf("&from=%s&to=%s", day.UTC().Format(time.RFC3339), day.Add(24*time.Hour).UTC().Format(time.RFC3339))
	if got := get(q); !reflect.DeepEqual(got, []string{"RT-2", "RT-3", "RT-4"}) {
		t.Fatalf("http window: %v", got)
	}
}
