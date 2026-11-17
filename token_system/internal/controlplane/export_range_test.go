package controlplane

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/billing"

	"github.com/gin-gonic/gin"
)

// The console's CSV export asks the paged lists for a creation-time window
// (`from` / `to`). These tests cover what needs no database: a bad window is a
// 400 on every list that takes one, and the recon-ticket list, which is a proxy
// to the billing service, hands the window over normalised.

type billingProbe struct {
	mu      sync.Mutex
	queries []url.Values
	srv     *httptest.Server
}

func (p *billingProbe) last(t *testing.T) url.Values {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queries) == 0 {
		t.Fatal("the billing service was not called")
	}
	return p.queries[len(p.queries)-1]
}

func (p *billingProbe) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.queries)
}

func rangeEnv(t *testing.T, caps ...string) (*gin.Engine, []*http.Cookie, *billingProbe) {
	t.Helper()
	probe := &billingProbe{}
	probe.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probe.mu.Lock()
		probe.queries = append(probe.queries, r.URL.Query())
		probe.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"items":[],"total":0,"page":1,"page_size":20}`)
	}))
	t.Cleanup(probe.srv.Close)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 3, Name: "ops", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: caps,
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "ops", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Billing:  billing.NewClient(probe.srv.URL),
	}
	r := s.Engine()
	return r, loginCookie(t, r, "ops", "secret1"), probe
}

func TestExportWindowBadInputIs400(t *testing.T) {
	r, cks, probe := rangeEnv(t, "tenant.read", "audit.read", "bill.read", "order.read", "recharge.read")
	bad := []struct{ name, qs string }{
		{"from is not a time", "from=yesterday"},
		{"to is not a time", "to=2026-13-45"},
		// a date as `to` means the END of that day (Nov 4 24:00 = Nov 5 00:00),
		// which is not after a `from` of Nov 5
		{"to ends before from starts", "from=2026-11-05&to=2026-11-04"},
		{"to before from", "from=2026-11-10&to=2026-11-02"},
		{"rfc3339 inverted", "from=2026-11-10T00:00:00Z&to=2026-11-09T00:00:00Z"},
		{"rfc3339 empty window", "from=2026-11-10T00:00:00Z&to=2026-11-10T00:00:00Z"},
	}
	for _, path := range []string{"/api/v1/tenants?page=1", "/api/v1/audit?page=1", "/api/v1/recon-tickets?page=1", "/api/v1/orders?page=1", "/api/v1/recharges?page=1"} {
		for _, c := range bad {
			w := doJSON(r, http.MethodGet, path+"&"+c.qs, "", cks)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("%s %s: status %d, want 400 (body %s)", path, c.name, w.Code, w.Body.String())
			}
			if code := errCode(t, w); code != "INVALID_FILTER" {
				t.Fatalf("%s %s: code %q, want INVALID_FILTER (body %s)", path, c.name, code, w.Body.String())
			}
		}
	}
	if probe.calls() != 0 {
		t.Fatalf("a rejected window must not reach the billing service, got %d calls", probe.calls())
	}
}

func TestReconTicketWindowReachesBillingNormalised(t *testing.T) {
	r, cks, probe := rangeEnv(t, "bill.read")
	local := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.Local) }

	// a plain date window: from = start of the first day, to = end of the last day
	w := doJSON(r, http.MethodGet, "/api/v1/recon-tickets?page=2&page_size=100&status=open&q=acme&from=2026-11-04&to=2026-11-04", "", cks)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	q := probe.last(t)
	wantFrom := local(2026, 11, 4).UTC().Format(time.RFC3339Nano)
	wantTo := local(2026, 11, 5).UTC().Format(time.RFC3339Nano)
	if q.Get("from") != wantFrom || q.Get("to") != wantTo {
		t.Fatalf("billing got from=%q to=%q, want %q .. %q (one whole local day)", q.Get("from"), q.Get("to"), wantFrom, wantTo)
	}
	for k, v := range map[string]string{"page": "2", "page_size": "100", "status": "open", "q": "acme"} {
		if q.Get(k) != v {
			t.Fatalf("param %s = %q, want %q (all other params must pass through)", k, q.Get(k), v)
		}
	}

	// an RFC 3339 window is the same instants
	doJSON(r, http.MethodGet, "/api/v1/recon-tickets?page=1&from=2026-11-04T01:00:00%2B08:00&to=2026-11-04T09:30:00%2B08:00", "", cks)
	q = probe.last(t)
	if q.Get("from") != "2026-11-03T17:00:00Z" || q.Get("to") != "2026-11-04T01:30:00Z" {
		t.Fatalf("rfc3339 window: from=%q to=%q", q.Get("from"), q.Get("to"))
	}

	// no window: nothing is invented
	doJSON(r, http.MethodGet, "/api/v1/recon-tickets?page=1", "", cks)
	q = probe.last(t)
	if _, ok := q["from"]; ok {
		t.Fatalf("from must be absent, got %q", q.Get("from"))
	}
	if _, ok := q["to"]; ok {
		t.Fatalf("to must be absent, got %q", q.Get("to"))
	}

	// only one bound
	doJSON(r, http.MethodGet, "/api/v1/recon-tickets?page=1&from=2026-11-04", "", cks)
	q = probe.last(t)
	if q.Get("from") != wantFrom {
		t.Fatalf("from only: %q", q.Get("from"))
	}
	if _, ok := q["to"]; ok {
		t.Fatalf("to must stay absent, got %q", q.Get("to"))
	}
}

// Orders and recharges are the lists with a date-range export in the customer portal.
// They are proxied to the billing service like the recon tickets, so the same
// rule holds: whatever reaches billing is a valid RFC 3339 window, and the other
// parameters (paging, filters) are not touched.
func TestPortalListsWindowReachesBillingNormalised(t *testing.T) {
	r, cks, probe := rangeEnv(t, "order.read", "recharge.read")
	local := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.Local) }
	for _, path := range []string{"/api/v1/orders", "/api/v1/recharges"} {
		w := doJSON(r, http.MethodGet, path+"?page=3&page_size=100&status=confirmed&type=TOPUP&from=2026-11-04T00:00:00%2B08:00&to=2026-11-04T23:59:59.999%2B08:00", "", cks)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d body %s", path, w.Code, w.Body.String())
		}
		q := probe.last(t)
		if q.Get("from") != "2026-11-03T16:00:00Z" || q.Get("to") != "2026-11-04T15:59:59.999Z" {
			t.Fatalf("%s: billing got from=%q to=%q", path, q.Get("from"), q.Get("to"))
		}
		for k, v := range map[string]string{"page": "3", "page_size": "100", "status": "confirmed", "type": "TOPUP"} {
			if q.Get(k) != v {
				t.Fatalf("%s: param %s = %q, want %q", path, k, q.Get(k), v)
			}
		}

		// a plain date is read like the other lists: a whole local day
		doJSON(r, http.MethodGet, path+"?page=1&from=2026-11-04&to=2026-11-04", "", cks)
		q = probe.last(t)
		if q.Get("from") != local(2026, 11, 4).UTC().Format(time.RFC3339Nano) || q.Get("to") != local(2026, 11, 5).UTC().Format(time.RFC3339Nano) {
			t.Fatalf("%s: date window from=%q to=%q", path, q.Get("from"), q.Get("to"))
		}

		// no window: nothing is invented
		doJSON(r, http.MethodGet, path+"?page=1", "", cks)
		q = probe.last(t)
		if _, ok := q["from"]; ok {
			t.Fatalf("%s: from must be absent, got %q", path, q.Get("from"))
		}
		if _, ok := q["to"]; ok {
			t.Fatalf("%s: to must be absent, got %q", path, q.Get("to"))
		}
	}
}