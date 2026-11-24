package controlplane

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
	"token_system/internal/store"
)

// pgDriver answers every query with "no rows" (and COUNT(*) with 137) and
// records the SQL and its arguments. It lets the HTTP layer of the paged lists
// be checked through the real router and middleware without a MySQL server:
// response shape, parameter wiring, clamping and the absence of caller text in
// the SQL. Correctness of the slices themselves is covered against real MySQL
// by paging_live_test.go.
type pgDriver struct{}
type pgConn struct{}
type pgStmt struct{ query string }
type pgRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type pgCall struct {
	query string
	args  []driver.Value
}

var (
	pgMu    sync.Mutex
	pgCalls []pgCall
)

func init() { sql.Register("cp-paging-canned", pgDriver{}) }

func (pgDriver) Open(string) (driver.Conn, error) { return pgConn{}, nil }

func (pgConn) Prepare(q string) (driver.Stmt, error) { return pgStmt{query: q}, nil }
func (pgConn) Close() error                          { return nil }
func (pgConn) Begin() (driver.Tx, error)             { return nil, io.ErrUnexpectedEOF }

func (pgStmt) Close() error  { return nil }
func (pgStmt) NumInput() int { return -1 }
func (pgStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

func (s pgStmt) Query(args []driver.Value) (driver.Rows, error) {
	q := strings.Join(strings.Fields(s.query), " ")
	pgMu.Lock()
	pgCalls = append(pgCalls, pgCall{query: q, args: append([]driver.Value(nil), args...)})
	pgMu.Unlock()
	if strings.Contains(q, "COUNT(*)") {
		return &pgRows{cols: []string{"count"}, rows: [][]driver.Value{{int64(137)}}}, nil
	}
	return &pgRows{cols: []string{}}, nil
}

func (r *pgRows) Columns() []string { return r.cols }
func (r *pgRows) Close() error      { return nil }
func (r *pgRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

// pgServer returns a GET helper that goes through the real router with the
// given scope and a session holding every capability the lists need.
func pgServer(t *testing.T, scope auth.DataScope) func(path string) (int, map[string]any) {
	t.Helper()
	pgMu.Lock()
	pgCalls = nil
	pgMu.Unlock()
	db, err := sql.Open("cp-paging-canned", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ident := auth.Identity{
		User:  auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles: []string{"platform_admin"},
		Capabilities: []string{
			"tenant.read", "iam.read", "channel.read", "route.read",
			"compute.pool.read", "compute.instance.read", "token.read", "provisioning.read",
		},
		DataScope: scope,
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    &store.Store{DB: db},
		Catalog:  catalog.NewService(catalog.NewStore(db)),
	}
	r := s.Engine()
	entry := "console"
	if scope.Type == "tenant" {
		entry = "portal"
	}
	cks := loginEntry(t, r, "root", "secret1", entry)
	return func(path string) (int, map[string]any) {
		w := doJSON(r, http.MethodGet, path, "", cks)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}
}

// pgListQuery returns the recorded SELECT that fetches rows (not the count).
func pgListQuery(t *testing.T, from string) pgCall {
	t.Helper()
	pgMu.Lock()
	defer pgMu.Unlock()
	for i := len(pgCalls) - 1; i >= 0; i-- {
		q := pgCalls[i].query
		if strings.HasPrefix(q, "SELECT") && !strings.Contains(q, "COUNT(*)") && strings.Contains(q, from) {
			return pgCalls[i]
		}
	}
	t.Fatalf("no row query on %q recorded: %v", from, pgCalls)
	return pgCall{}
}

// afterFrom is the part from the outermost FROM on: where caller text would
// end up if it leaked. (The select list legitimately names columns.)
func afterFrom(q string) string {
	if i := strings.LastIndex(q, " FROM "); i >= 0 {
		return q[i:]
	}
	return q
}

func pgQueries() []string {
	pgMu.Lock()
	defer pgMu.Unlock()
	out := make([]string, 0, len(pgCalls))
	for _, c := range pgCalls {
		out = append(out, c.query)
	}
	return out
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type pagedList struct {
	name   string
	path   string
	from   string   // marker of the row query (the pool list also reads GPU coverage)
	legacy []string // top-level keys of the unpaged response
	// defaultOrder is the ORDER BY of the unsorted list (as it always was).
	defaultOrder string
	// sort is a whitelisted key and its column, searchCols the LIKE columns.
	sort, sortCol string
	searchCols    int
}

var pagedLists = []pagedList{
	{"tenants", "/api/v1/tenants", "FROM tenant", []string{"items"}, "ORDER BY id ASC", "name", "name ASC", 1},
	{"users", "/api/v1/iam/users", "FROM admin_user", []string{"items"}, "ORDER BY id ASC", "status", "status ASC", 4},
	{"channels", "/api/v1/channels", "FROM channel", []string{"items"}, "ORDER BY id ASC", "name", "name ASC", 3},
	{"routes", "/api/v1/routes", "FROM model_route r", []string{"items"}, "ORDER BY r.public_model ASC, r.id ASC", "channel", "c.name ASC", 3},
	{"pools", "/api/v1/compute/pools", "FROM compute_pool p", []string{"items", "node_ready"}, "ORDER BY p.id ASC", "capacity", "p.capacity ASC", 3},
	{"instances", "/api/v1/compute/instances", "FROM compute_instance i", []string{"items"}, "ORDER BY i.created_at DESC, i.instance_id DESC", "model", "i.model ASC", 3},
	{"tokens", "/api/v1/tokens", "FROM token t", []string{"items"}, "ORDER BY t.id DESC", "tenant", "n.name ASC", 3},
}

// Without `page` every list answers as it did before the paging contract: the
// same body keys, no LIMIT, no search clause, the original order.
func TestUnpagedListsKeepLegacyShape(t *testing.T) {
	for _, pl := range pagedLists {
		t.Run(pl.name, func(t *testing.T) {
			get := pgServer(t, auth.DataScope{Type: "platform"})
			// q/sort/order/page_size without page must not change anything either
			code, body := get(pl.path + "?q=zzz&sort=name&order=desc&page_size=3")
			if code != http.StatusOK {
				t.Fatalf("status %d body %v", code, body)
			}
			got := keysOf(body)
			want := append([]string(nil), pl.legacy...)
			sort.Strings(want)
			if strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("body keys %v, want exactly %v", got, want)
			}
			if _, ok := body["items"].([]any); !ok {
				t.Fatalf("items must be an array, got %T", body["items"])
			}
			q := pgListQuery(t, pl.from).query
			for _, banned := range []string{"LIMIT ?", "LIKE", "zzz", "OFFSET"} {
				if strings.Contains(q, banned) {
					t.Fatalf("unpaged query contains %q: %s", banned, q)
				}
			}
			if !strings.Contains(q, pl.defaultOrder) {
				t.Fatalf("unpaged order changed, want %q in: %s", pl.defaultOrder, q)
			}
			for _, sq := range pgQueries() {
				if strings.Contains(sq, "COUNT(*)") {
					t.Fatalf("unpaged list ran a count query: %s", sq)
				}
			}
		})
	}
}

func TestPagedListsContract(t *testing.T) {
	for _, pl := range pagedLists {
		t.Run(pl.name, func(t *testing.T) {
			get := pgServer(t, auth.DataScope{Type: "platform"})

			// page_size=500 is clamped to 100; page 3 -> OFFSET 200
			code, body := get(pl.path + "?page=3&page_size=500")
			if code != http.StatusOK {
				t.Fatalf("status %d body %v", code, body)
			}
			if asInt(t, body["total"]) != 137 || asInt(t, body["page"]) != 3 || asInt(t, body["page_size"]) != 100 {
				t.Fatalf("total/page/page_size = %v/%v/%v, want 137/3/100", body["total"], body["page"], body["page_size"])
			}
			if items, ok := body["items"].([]any); !ok || len(items) != 0 {
				t.Fatalf("items must be an empty array, got %v", body["items"])
			}
			if pl.name == "pools" {
				if _, ok := body["node_ready"]; !ok {
					t.Fatalf("the pool list keeps node_ready on a paged response: %v", body)
				}
			}
			call := pgListQuery(t, pl.from)
			if !strings.Contains(call.query, "LIMIT ? OFFSET ?") || !strings.Contains(call.query, pl.defaultOrder) {
				t.Fatalf("paged query: %s", call.query)
			}
			n := len(call.args)
			if call.args[n-2] != int64(100) || call.args[n-1] != int64(200) {
				t.Fatalf("LIMIT/OFFSET args %v, want 100/200", call.args[n-2:])
			}

			// default page_size is 20; a bad page becomes 1
			code, body = get(pl.path + "?page=abc")
			if code != http.StatusOK || asInt(t, body["page"]) != 1 || asInt(t, body["page_size"]) != 20 {
				t.Fatalf("defaults: status %d page/page_size = %v/%v, want 1/20", code, body["page"], body["page_size"])
			}
			if call = pgListQuery(t, pl.from); call.args[len(call.args)-2] != int64(20) || call.args[len(call.args)-1] != int64(0) {
				t.Fatalf("default LIMIT/OFFSET %v", call.args)
			}
		})
	}
}

func TestPagedListsSearchAndSort(t *testing.T) {
	for _, pl := range pagedLists {
		t.Run(pl.name, func(t *testing.T) {
			get := pgServer(t, auth.DataScope{Type: "platform"})
			qs := url.Values{"page": {"1"}, "q": {"ac_me"}, "sort": {pl.sort}, "order": {"desc"}}
			if code, body := get(pl.path + "?" + qs.Encode()); code != http.StatusOK {
				t.Fatalf("status %d body %v", code, body)
			}
			call := pgListQuery(t, pl.from)
			if !strings.Contains(call.query, "ESCAPE '!'") {
				t.Fatalf("search clause missing: %s", call.query)
			}
			if !strings.Contains(call.query, strings.Replace(pl.sortCol, "ASC", "DESC", 1)) {
				t.Fatalf("sort %s desc not applied, want %q in: %s", pl.sort, pl.sortCol, call.query)
			}
			likes := 0
			for _, a := range call.args {
				if a == "%ac!_me%" {
					likes++
				}
			}
			if likes != pl.searchCols {
				t.Fatalf("search args: %d escaped patterns in %v, want %d", likes, call.args, pl.searchCols)
			}
			if strings.Contains(call.query, "ac_me") {
				t.Fatalf("q must be a bound argument, not part of the SQL: %s", call.query)
			}
		})
	}
}

// Anything in sort/order/q that is not a plain value must not reach the SQL
// text, and an unknown sort key means the list's default order.
func TestPagedListsRejectInjection(t *testing.T) {
	evil := []string{
		"id; DROP TABLE tenant;--",
		"name`; DELETE FROM channel; #",
		"(SELECT SLEEP(5))",
		"password_hash",
		"' OR '1'='1",
		"1,(SELECT 1)",
	}
	for _, pl := range pagedLists {
		for _, bad := range evil {
			t.Run(pl.name+"/"+bad, func(t *testing.T) {
				get := pgServer(t, auth.DataScope{Type: "platform"})
				qs := url.Values{"page": {"1"}, "sort": {bad}, "order": {bad}, "q": {bad}}
				if code, body := get(pl.path + "?" + qs.Encode()); code != http.StatusOK {
					t.Fatalf("status %d body %v", code, body)
				}
				for _, q := range pgQueries() {
					for _, frag := range []string{"DROP", "DELETE", "SLEEP", "OR '1'", "password_hash", "1,(SELECT"} {
						if strings.Contains(afterFrom(q), frag) {
							t.Fatalf("caller text %q reached the SQL: %s", frag, q)
						}
					}
				}
				if q := pgListQuery(t, pl.from).query; !strings.Contains(q, pl.defaultOrder) {
					t.Fatalf("an unknown sort must give the default order %q, got: %s", pl.defaultOrder, q)
				}
			})
		}
	}
}

// omit_closed is the customer page: 停用 is deletion, so only active and
// grace_period come back. A list that does not ask still returns every status,
// because bills and provisioning pick tenants from the unfiltered list.
func TestPagedTenantListOmitsClosedWhenAsked(t *testing.T) {
	get := pgServer(t, auth.DataScope{Type: "platform"})
	code, body := get("/api/v1/tenants?page=1")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	call := pgListQuery(t, "FROM tenant")
	if strings.Contains(call.query, "status IN") {
		t.Fatalf("the default list must still return closed tenants: %s", call.query)
	}
	code, body = get("/api/v1/tenants?page=1&omit_closed=1")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	call = pgListQuery(t, "FROM tenant")
	if !strings.Contains(call.query, "status IN (?, ?)") {
		t.Fatalf("omit_closed must keep only open statuses: %s", call.query)
	}
	var got []string
	for _, a := range call.args {
		if s, ok := a.(string); ok {
			got = append(got, s)
		}
	}
	if len(got) < 2 || got[0] != "active" || got[1] != "grace_period" {
		t.Fatalf("status args %v, want active then grace_period", call.args)
	}
	code, body = get("/api/v1/tenants?page=1&omit_closed=0")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	call = pgListQuery(t, "FROM tenant")
	if strings.Contains(call.query, "status IN") {
		t.Fatalf("omit_closed other than 1 must not filter: %s", call.query)
	}
}

// A tenant-scoped session sees only itself in the tenant list, also when paged.
func TestPagedTenantListIsScoped(t *testing.T) {
	tid := int64(9)
	get := pgServer(t, auth.DataScope{Type: "tenant", TenantID: &tid})
	code, body := get("/api/v1/tenants?page=1&tenant_id=5&q=x")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	call := pgListQuery(t, "FROM tenant")
	if !strings.Contains(call.query, "id = ?") || call.args[0] != int64(9) {
		t.Fatalf("a tenant session must be filtered to its own tenant: %s %v", call.query, call.args)
	}
	for _, a := range call.args {
		if a == int64(5) || a == "5" {
			t.Fatalf("tenant_id=5 from the query string reached SQL: %v", call.args)
		}
	}
}

// Without capability the paged request is refused like the unpaged one.
func TestPagedListsNeedCapability(t *testing.T) {
	db, _ := sql.Open("cp-paging-canned", "")
	defer db.Close()
	ident := auth.Identity{
		User: auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"}, Roles: []string{"platform_admin"},
		Capabilities: []string{"price.read"}, DataScope: auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    &store.Store{DB: db},
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	for _, pl := range pagedLists {
		if w := doJSON(r, http.MethodGet, pl.path+"?page=1", "", cks); w.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", pl.name, w.Code)
		}
	}
}

// The resource list already paged; it now also says which page it served and
// the page size it applied (capped), like the other paged lists.
func TestResourceListEchoesPage(t *testing.T) {
	get := pgServer(t, auth.DataScope{Type: "platform"})
	code, body := get("/api/v1/resources?page=3&page_size=500")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	if asInt(t, body["total"]) != 137 || asInt(t, body["page"]) != 3 || asInt(t, body["page_size"]) != 200 {
		t.Fatalf("total/page/page_size = %v/%v/%v, want 137/3/200 (the cap of this list)", body["total"], body["page"], body["page_size"])
	}
	code, body = get("/api/v1/resources")
	if code != http.StatusOK || asInt(t, body["page"]) != 1 || asInt(t, body["page_size"]) != 50 {
		t.Fatalf("defaults: status %d page/page_size = %v/%v, want 1/50 (the old default)", code, body["page"], body["page_size"])
	}
}
