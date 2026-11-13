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

// Needs a MySQL server (MYSQL_DSN's database name is only a prefix, see
// internal/testdb):
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13330)/rt?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/commerce -run ReconTicketLive -v
func TestReconTicketLiveListPagingSearchSort(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// tickets point at bills; the bills are not what is under test, so the
	// foreign keys are switched off for the seeding connection only
	conn, err := st.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS = 0"); err != nil {
		t.Fatal(err)
	}
	tenants := map[int64]string{}
	for _, name := range []string{"Acme Corp", "Beta_Labs", "Gamma"} {
		res, err := conn.ExecContext(ctx, `INSERT INTO tenant (name) VALUES (?)`, name)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		tenants[id] = name
	}
	var tenantIDs []int64
	for id := range tenants {
		tenantIDs = append(tenantIDs, id)
	}
	sort.Slice(tenantIDs, func(i, j int) bool { return tenantIDs[i] < tenantIDs[j] })

	const n = 25
	base := time.Now().Add(-time.Hour)
	for i := 1; i <= n; i++ {
		_, err := conn.ExecContext(ctx, `
			INSERT INTO recon_ticket (ticket_no, bill_no, tenant_id, status, created_at)
			VALUES (?, ?, ?, ?, ?)`,
			fmt.Sprintf("RT-%02d", i), fmt.Sprintf("BILL-%02d", i), tenantIDs[i%3],
			map[bool]string{true: "open", false: "closed"}[i%2 == 0], base.Add(time.Duration(i)*time.Minute))
		if err != nil {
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
		return ids, total
	}

	// no paging parameters: page 1, 20 rows, newest first (as before)
	ids, total := list(ReconTicketFilter{})
	if total != n || len(ids) != 20 || ids[0] != "RT-25" || ids[19] != "RT-06" {
		t.Fatalf("default page: total %d, %d rows, %v", total, len(ids), ids)
	}
	// page 2 of size 2 = third and fourth newest
	ids, total = list(ReconTicketFilter{Page: 2, PageSize: 2})
	if total != n || !reflect.DeepEqual(ids, []string{"RT-23", "RT-22"}) {
		t.Fatalf("page 2/2: total %d, %v", total, ids)
	}
	// page_size 500 is capped at 100: all 25 rows
	if ids, _ = list(ReconTicketFilter{PageSize: 500}); len(ids) != n {
		t.Fatalf("page_size 500: %d rows", len(ids))
	}

	// q: ticket number, bill number, tenant name; case-insensitive
	if ids, total = list(ReconTicketFilter{Query: "rt-07"}); total != 1 || ids[0] != "RT-07" {
		t.Fatalf("q=rt-07: %d %v", total, ids)
	}
	if ids, total = list(ReconTicketFilter{Query: "BILL-1"}); total != 10 { // 10..19
		t.Fatalf("q=BILL-1: %d %v", total, ids)
	}
	var wantAcme int
	for i := 1; i <= n; i++ {
		if tenantIDs[i%3] == tenantIDs[0] {
			wantAcme++
		}
	}
	if _, total = list(ReconTicketFilter{Query: "acme"}); total != wantAcme {
		t.Fatalf("q=acme: total %d, want %d", total, wantAcme)
	}
	// an underscore or percent in q is literal: "Beta_Labs" is found by "ta_l", "taxl" is not
	if _, total = list(ReconTicketFilter{Query: "ta_l"}); total == 0 {
		t.Fatal("q=ta_l should find the tenant Beta_Labs literally")
	}
	if _, total = list(ReconTicketFilter{Query: "taxl"}); total != 0 {
		t.Fatalf("q=taxl: total %d", total)
	}
	if _, total = list(ReconTicketFilter{Query: "BILL_1"}); total != 0 {
		t.Fatalf("q=BILL_1: total %d; `_` must not be a wildcard", total)
	}
	if _, total = list(ReconTicketFilter{Query: "%"}); total != 0 {
		t.Fatalf("q=%%: total %d; `%%` must not be a wildcard", total)
	}
	// q combines with the existing filters
	if _, total = list(ReconTicketFilter{Query: "BILL-1", Status: "closed"}); total != 5 { // 10,12,14,16,18
		t.Fatalf("q + status: total %d", total)
	}

	// sort: whitelisted keys in both directions; unknown key = legacy order
	asc, _ := list(ReconTicketFilter{PageSize: 100, Sort: "bill_no", Order: "asc"})
	desc, _ := list(ReconTicketFilter{PageSize: 100, Sort: "bill_no", Order: "desc"})
	if asc[0] != "RT-01" || desc[0] != "RT-25" {
		t.Fatalf("sort bill_no: asc starts %s, desc starts %s", asc[0], desc[0])
	}
	legacy, _ := list(ReconTicketFilter{PageSize: 100})
	for _, bad := range []string{"detail", "x; DROP TABLE recon_ticket", "t.created_at", "tn.name"} {
		if got, _ := list(ReconTicketFilter{PageSize: 100, Sort: bad, Order: "asc"}); !reflect.DeepEqual(got, legacy) {
			t.Fatalf("sort=%q must give the legacy order", bad)
		}
	}
	if byTenant, _ := list(ReconTicketFilter{PageSize: 100, Sort: "tenant", Order: "desc"}); len(byTenant) != n {
		t.Fatalf("sort tenant: %d rows", len(byTenant))
	}
	var cnt int
	if err := st.DB.QueryRow("SELECT COUNT(*) FROM recon_ticket").Scan(&cnt); err != nil || cnt != n {
		t.Fatalf("recon_ticket damaged: %d %v", cnt, err)
	}

	// the HTTP handler echoes the page size that was applied, not the one asked for
	svc := &Service{Store: s}
	mux := http.NewServeMux()
	Register(mux, svc)
	get := func(target string) map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", target, w.Code, w.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	body := get("/internal/v1/recon-tickets?page=2&page_size=500")
	if body["page_size"].(float64) != 100 || body["page"].(float64) != 2 || body["total"].(float64) != n {
		t.Fatalf("page_size must be echoed capped: %v", body)
	}
	body = get("/internal/v1/recon-tickets")
	if body["page_size"].(float64) != 20 || body["page"].(float64) != 1 || len(body["items"].([]any)) != 20 {
		t.Fatalf("unparameterised request must stay page 1 / 20: %v", body)
	}
	body = get("/internal/v1/recon-tickets?q=RT-07&sort=bill_no&order=desc")
	if body["total"].(float64) != 1 {
		t.Fatalf("q over HTTP: %v", body)
	}
}
