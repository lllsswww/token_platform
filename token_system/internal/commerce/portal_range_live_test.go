//go:build live

package commerce

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"

	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (see recon_ticket_live_test.go for the DSN):
//
//	go test -tags live ./internal/commerce -run PortalRangeLive -v
//
// The customer portal exports orders and recharges for a window of whole local
// days. Both lists read `from` / `to` as an inclusive creation-time window, and
// the page asks for "00:00 of the first day" .. "00:00 of the next day minus one
// millisecond", so a row stamped exactly at the next midnight must stay out and
// one a millisecond before it must stay in.
func TestPortalRangeLive(t *testing.T) {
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
	res, err := conn.ExecContext(ctx, `INSERT INTO tenant (name) VALUES ('portal-range-co')`)
	if err != nil {
		t.Fatal(err)
	}
	tenantID, _ := res.LastInsertId()
	res, err = conn.ExecContext(ctx, `INSERT INTO tenant (name) VALUES ('portal-range-other')`)
	if err != nil {
		t.Fatal(err)
	}
	otherID, _ := res.LastInsertId()

	day := time.Date(2026, 10, 10, 0, 0, 0, 0, time.Local)
	endOfDay := day.Add(24*time.Hour - time.Millisecond)
	rows := []struct {
		no     string
		tenant int64
		status string
		at     time.Time
	}{
		{"X-1", tenantID, "created", day.Add(-time.Millisecond)},
		{"X-2", tenantID, "created", day},
		{"X-3", tenantID, "confirmed", day.Add(12 * time.Hour)},
		{"X-4", tenantID, "created", endOfDay},
		{"X-5", tenantID, "created", day.Add(24 * time.Hour)},
		{"X-6", tenantID, "confirmed", day.Add(72 * time.Hour)},
		{"X-7", otherID, "created", day.Add(time.Hour)},
	}
	for _, r := range rows {
		if _, err := conn.ExecContext(ctx, `
			INSERT INTO recharge (recharge_no, tenant_id, amount, status, created_at) VALUES (?, ?, 10, ?, ?)`,
			"R"+r.no, r.tenant, r.status, r.at); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO `order` (order_no, tenant_id, total_amount, status, created_at) VALUES (?, ?, 10, ?, ?)",
			"O"+r.no, r.tenant, r.status, r.at); err != nil {
			t.Fatal(err)
		}
	}

	s := NewStore(st.DB)
	type lister func(f ListFilter) ([]string, int)
	lists := map[string]lister{
		"recharges": func(f ListFilter) ([]string, int) {
			items, total, err := s.ListRecharges(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(items))
			for _, it := range items {
				ids = append(ids, it.RechargeNo[1:])
			}
			sort.Strings(ids)
			return ids, total
		},
		"orders": func(f ListFilter) ([]string, int) {
			items, total, err := s.ListOrders(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			ids := make([]string, 0, len(items))
			for _, it := range items {
				ids = append(ids, it.OrderNo[1:])
			}
			sort.Strings(ids)
			return ids, total
		},
	}
	for name, list := range lists {
		check := func(label string, f ListFilter, want ...string) {
			t.Helper()
			f.TenantID = tenantID
			f.PageSize = 100
			got, total := list(f)
			if want == nil {
				want = []string{}
			}
			if !reflect.DeepEqual(got, want) || total != len(want) {
				t.Fatalf("%s %s: got %v (total %d), want %v", name, label, got, total, want)
			}
		}
		check("no window", ListFilter{}, "X-1", "X-2", "X-3", "X-4", "X-5", "X-6")
		check("one local day, as the page asks for it", ListFilter{From: day, To: endOfDay}, "X-2", "X-3", "X-4")
		check("the instant of from is in, the millisecond before it is out", ListFilter{From: day, To: day.Add(time.Hour)}, "X-2")
		check("a row a millisecond before the next midnight is in, the next midnight is out", ListFilter{From: day.Add(13 * time.Hour), To: endOfDay}, "X-4")
		check("to is inclusive (that is why the page sends minus one millisecond)", ListFilter{From: day, To: day.Add(24 * time.Hour)}, "X-2", "X-3", "X-4", "X-5")
		check("from only", ListFilter{From: day.Add(24 * time.Hour)}, "X-5", "X-6")
		check("to only", ListFilter{To: day}, "X-1", "X-2")
		check("with status", ListFilter{Status: "confirmed", From: day, To: day.Add(96 * time.Hour)}, "X-3", "X-6")
		check("empty", ListFilter{From: day.Add(240 * time.Hour)})

		// another tenant's row is never in a tenant-scoped window
		got, _ := list(ListFilter{TenantID: otherID, From: day, To: endOfDay, PageSize: 100})
		if !reflect.DeepEqual(got, []string{"X-7"}) {
			t.Fatalf("%s other tenant: %v", name, got)
		}

		// paging: the total is the window, the pages together are the window
		var seen []string
		for page := 1; page <= 2; page++ {
			items, total := list(ListFilter{TenantID: tenantID, From: day, To: day.Add(96 * time.Hour), Page: page, PageSize: 3})
			if total != 5 { // X-2..X-6
				t.Fatalf("%s page %d: total %d, want 5", name, page, total)
			}
			seen = append(seen, items...)
		}
		sort.Strings(seen)
		if !reflect.DeepEqual(seen, []string{"X-2", "X-3", "X-4", "X-5", "X-6"}) {
			t.Fatalf("%s pages together: %v", name, seen)
		}
	}

	// the billing HTTP handlers read RFC 3339 `from` / `to`
	h := &HTTPAPI{Svc: &Service{Store: s}}
	get := func(serve func(http.ResponseWriter, *http.Request), path string) []string {
		t.Helper()
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d %s", path, w.Code, w.Body.String())
		}
		var body struct {
			Items []struct {
				RechargeNo string `json:"recharge_no"`
				OrderNo    string `json:"order_no"`
			} `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, it := range body.Items {
			id := it.RechargeNo + it.OrderNo
			out = append(out, id[1:])
		}
		sort.Strings(out)
		return out
	}
	window := "&from=" + day.UTC().Format(time.RFC3339Nano) + "&to=" + endOfDay.UTC().Format(time.RFC3339Nano)
	base := "?page_size=100&tenant_id=" + strconv.FormatInt(tenantID, 10)
	want := []string{"X-2", "X-3", "X-4"}
	if got := get(h.recharges, "/internal/v1/recharges"+base+window); !reflect.DeepEqual(got, want) {
		t.Fatalf("http recharges window: %v", got)
	}
	if got := get(h.orders, "/internal/v1/orders"+base+window); !reflect.DeepEqual(got, want) {
		t.Fatalf("http orders window: %v", got)
	}
}
