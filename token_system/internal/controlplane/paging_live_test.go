//go:build live

package controlplane

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (the database name in MYSQL_DSN is only a prefix;
// internal/testdb creates a fresh database for the test and drops it):
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13330)/pg?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/controlplane -run PagingLive -v
//
// Seeds 25 rows of every paged list and drives the real router and the real
// store: the slices must be the right rows, the pages together must be the
// unpaged list in its order, `q` and `sort` must act, and the unpaged calls
// must still return everything.
const pgSeed = 25

type liveList struct {
	name string
	path string
	id   string // the key identifying a row in the JSON
	// match is a q that hits exactly one row, wild is a q whose `_` would match
	// every row if it were a wildcard but matches none when taken literally.
	match, wild string
	// sortKey sorts by a text column; field is the JSON key checked for order.
	sortKey, field string
}

var liveLists = []liveList{
	{"tenants", "/api/v1/tenants", "id", "pg-t-07", "pg_t", "name", "name"},
	{"users", "/api/v1/iam/users", "id", "pg-u-07", "pg_u", "name", "name"},
	{"channels", "/api/v1/channels", "id", "pg-c-07", "pg_c", "name", "name"},
	{"routes", "/api/v1/routes", "id", "pg-m-07", "pg_m", "upstream_model", "upstream_model"},
	{"pools", "/api/v1/compute/pools", "id", "pg-p-07", "pg_p", "name", "name"},
	{"instances", "/api/v1/compute/instances", "instance_id", "pg-i-07", "pg_i", "model", "model"},
	{"tokens", "/api/v1/tokens", "id", "pg-k-07", "pg_k", "name", "name"},
}

func seedPagingLive(t *testing.T, st *store.Store) {
	t.Helper()
	tenantID, err := st.CreateTenant(store.Tenant{Name: "pg-owner", Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid})
	if err != nil {
		t.Fatal(err)
	}
	var firstChannel, firstPool int64
	for i := 1; i <= pgSeed; i++ {
		n := fmt.Sprintf("%02d", i)
		if _, err := st.CreateTenant(store.Tenant{Name: "pg-t-" + n, Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateAdminUser("pg-u-"+n, "hash", "active"); err != nil {
			t.Fatal(err)
		}
		cid, err := st.CreateChannel(store.Channel{Name: "pg-c-" + n, BaseURL: "http://127.0.0.1:1/" + n, CredentialRef: "ref", Status: "enabled"})
		if err != nil {
			t.Fatal(err)
		}
		if firstChannel == 0 {
			firstChannel = cid
		}
		// the public model is the same for every route so the default order
		// (public_model, id) falls back on id; upstream_model carries the name
		if _, err := st.CreateRoute(store.ModelRoute{PublicModel: "pg-model", ChannelID: cid, UpstreamModel: "pg-m-" + n, Status: "enabled", Weight: 1}); err != nil {
			t.Fatal(err)
		}
		pid, err := st.CreateComputePool(store.ComputePool{Name: "pg-p-" + n, ClusterRef: "pg-cluster", GPUType: "pg-gpu", Capacity: 100 - i, Status: store.PoolActive})
		if err != nil {
			t.Fatal(err)
		}
		if firstPool == 0 {
			firstPool = pid
		}
		if _, err := st.DB.Exec(`INSERT INTO compute_instance (instance_id, pool_id, model, status, gpu_count, created_at)
			VALUES (?, ?, ?, 'running', 1, ?)`, "inst-"+n, firstPool, "pg-i-"+n, time.Now().Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateToken(store.Token{TenantID: tenantID, Name: "pg-k-" + n, TokenHash: fmt.Sprintf("%064d", i), TokenPrefix: "pgk" + n, Status: "active"}); err != nil {
			t.Fatal(err)
		}
	}
}

func liveGet(t *testing.T, get func(string) (int, map[string]any), path string) map[string]any {
	t.Helper()
	code, body := get(path)
	if code != http.StatusOK {
		t.Fatalf("GET %s: status %d body %v", path, code, body)
	}
	return body
}

func idsOf(t *testing.T, body map[string]any, key string) []string {
	t.Helper()
	items, _ := body["items"].([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		m := it.(map[string]any)
		out = append(out, fmt.Sprint(m[key]))
	}
	return out
}

func TestPagingLive(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	seedPagingLive(t, st)

	ident := auth.Identity{
		User:  auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles: []string{"platform_admin"},
		Capabilities: []string{
			"tenant.read", "iam.read", "channel.read", "route.read",
			"compute.pool.read", "compute.instance.read", "token.read",
		},
		DataScope: auth.DataScope{Type: "platform"},
	}
	s := &Server{
		Auth:     &stubAuth{name: "root", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    st,
	}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	get := func(path string) (int, map[string]any) {
		w := doJSON(r, http.MethodGet, path, "", cks)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body
	}

	for _, ll := range liveLists {
		t.Run(ll.name, func(t *testing.T) {
			// unpaged: the whole list, only the legacy keys, even beyond one page
			legacy := liveGet(t, get, ll.path+"?q=pg-nothing&sort=name&order=desc&page_size=3")
			all := idsOf(t, legacy, ll.id)
			if len(all) < pgSeed {
				t.Fatalf("unpaged list has %d rows, want at least the %d seeded (it must not be cut to a page)", len(all), pgSeed)
			}
			wantKeys := []string{"items"}
			if ll.name == "pools" {
				wantKeys = []string{"items", "node_ready"}
			}
			if got := keysOf(legacy); !reflect.DeepEqual(got, wantKeys) {
				t.Fatalf("unpaged keys %v, want %v", got, wantKeys)
			}
			var total int
			if err := st.DB.QueryRow("SELECT COUNT(*) FROM " + liveTable(ll.name)).Scan(&total); err != nil {
				t.Fatal(err)
			}
			if total != len(all) {
				t.Fatalf("unpaged returned %d rows, table has %d", len(all), total)
			}

			// page=2&page_size=2 is rows 3 and 4 of the default order, total is exact
			body := liveGet(t, get, ll.path+"?page=2&page_size=2")
			if asInt(t, body["total"]) != total || asInt(t, body["page"]) != 2 || asInt(t, body["page_size"]) != 2 {
				t.Fatalf("total/page/page_size = %v/%v/%v, want %d/2/2", body["total"], body["page"], body["page_size"], total)
			}
			if got := idsOf(t, body, ll.id); !reflect.DeepEqual(got, all[2:4]) {
				t.Fatalf("page 2 = %v, want rows 3-4 of the default order %v", got, all[2:4])
			}

			// page_size=500 is clamped to 100
			body = liveGet(t, get, ll.path+"?page=1&page_size=500")
			if asInt(t, body["page_size"]) != 100 {
				t.Fatalf("page_size echo %v, want 100", body["page_size"])
			}
			if n := len(idsOf(t, body, ll.id)); n != min(total, 100) {
				t.Fatalf("page_size=500 gave %d rows, want %d", n, min(total, 100))
			}

			// the pages together are the unpaged list, in the same order, once each
			var walked []string
			for page := 1; ; page++ {
				b := liveGet(t, get, fmt.Sprintf("%s?page=%d&page_size=7", ll.path, page))
				ids := idsOf(t, b, ll.id)
				if len(ids) == 0 {
					break
				}
				walked = append(walked, ids...)
				if page > 50 {
					t.Fatal("paging does not end")
				}
			}
			if !reflect.DeepEqual(walked, all) {
				t.Fatalf("pages concatenated = %v\nunpaged = %v", walked, all)
			}
			// past the last page: empty, total unchanged
			body = liveGet(t, get, ll.path+"?page=999&page_size=20")
			if len(idsOf(t, body, ll.id)) != 0 || asInt(t, body["total"]) != total {
				t.Fatalf("page 999: %v", body)
			}

			// q hits one row; the underscore of `wild` is literal, so it hits none
			body = liveGet(t, get, ll.path+"?page=1&q="+url.QueryEscape(ll.match))
			if asInt(t, body["total"]) != 1 || len(idsOf(t, body, ll.id)) != 1 {
				t.Fatalf("q=%s: total %v items %v, want exactly 1", ll.match, body["total"], body["items"])
			}
			body = liveGet(t, get, ll.path+"?page=1&q="+url.QueryEscape(strings.ToUpper(ll.match)))
			if asInt(t, body["total"]) != 1 {
				t.Fatalf("q is case-insensitive: total %v", body["total"])
			}
			body = liveGet(t, get, ll.path+"?page=1&q="+url.QueryEscape(ll.wild))
			if asInt(t, body["total"]) != 0 {
				t.Fatalf("q=%s: total %v; `_` must not act as a wildcard", ll.wild, body["total"])
			}
			body = liveGet(t, get, ll.path+"?page=1&q=%25")
			if asInt(t, body["total"]) != 0 {
				t.Fatalf("q=%%: total %v; `%%` must not act as a wildcard", body["total"])
			}

			// sort by a text column, both directions; an unknown key is the default order
			asc := liveGet(t, get, ll.path+"?page=1&page_size=100&sort="+ll.sortKey+"&order=asc")
			desc := liveGet(t, get, ll.path+"?page=1&page_size=100&sort="+ll.sortKey+"&order=desc")
			a, d := fieldsOf(asc, ll.field), fieldsOf(desc, ll.field)
			if !sort.StringsAreSorted(a) {
				t.Fatalf("asc not sorted: %v", a)
			}
			if !sort.SliceIsSorted(d, func(i, j int) bool { return d[i] > d[j] }) {
				t.Fatalf("desc not sorted: %v", d)
			}
			if a[0] == d[0] {
				t.Fatalf("asc and desc start with the same value %q", a[0])
			}
			bad := liveGet(t, get, ll.path+"?page=1&page_size=100&sort=password_hash%3B%20DROP%20TABLE%20tenant&order=desc")
			if got := idsOf(t, bad, ll.id); !reflect.DeepEqual(got, idsOf(t, liveGet(t, get, ll.path+"?page=1&page_size=100"), ll.id)) {
				t.Fatalf("unknown sort key must give the default order, got %v", got)
			}
		})
	}

	// the schema must still be intact after the hostile sort values above
	var n int
	if err := st.DB.QueryRow("SELECT COUNT(*) FROM tenant").Scan(&n); err != nil || n == 0 {
		t.Fatalf("tenant table damaged: %d %v", n, err)
	}

	// q on the pool/instance filters of the instance list still combine
	body := liveGet(t, get, "/api/v1/compute/instances?page=1&status=running&q=pg-i-0")
	if asInt(t, body["total"]) != 9 { // 01..09
		t.Fatalf("status filter + q: total %v, want 9", body["total"])
	}
	body = liveGet(t, get, "/api/v1/compute/instances?page=1&status=failed&q=pg-i-0")
	if asInt(t, body["total"]) != 0 {
		t.Fatalf("status filter must still apply: total %v", body["total"])
	}
	// a numeric q also finds a tenant by id
	var id int64
	if err := st.DB.QueryRow("SELECT id FROM tenant WHERE name = 'pg-t-03'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	body = liveGet(t, get, fmt.Sprintf("/api/v1/tenants?page=1&q=%d", id))
	found := false
	for _, v := range idsOf(t, body, "id") {
		found = found || v == fmt.Sprint(id)
	}
	if !found {
		t.Fatalf("q=%d should find tenant %d: %v", id, id, body)
	}
}

func fieldsOf(body map[string]any, key string) []string {
	items, _ := body["items"].([]any)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, fmt.Sprint(it.(map[string]any)[key]))
	}
	return out
}

func liveTable(list string) string {
	return map[string]string{
		"tenants": "tenant", "users": "admin_user", "channels": "channel", "routes": "model_route",
		"pools": "compute_pool", "instances": "compute_instance", "tokens": "token",
	}[list]
}

// EXPLAIN of the search queries on a table big enough to matter: LIKE '%…%'
// scans, which is the known cost of substring search; the plan is logged so a
// reviewer can see which lists will need a different approach at scale.
func TestPagingLiveExplain(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600; i++ {
		if _, err := st.CreateTenant(store.Tenant{Name: fmt.Sprintf("explain-%04d", i), Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid}); err != nil {
			t.Fatal(err)
		}
	}
	queries := map[string]string{
		"tenants q=":        "EXPLAIN SELECT id, name FROM tenant WHERE (name LIKE '%explain-19%' ESCAPE '!' OR id = 19) ORDER BY id ASC LIMIT 20 OFFSET 0",
		"tenants page only": "EXPLAIN SELECT id, name FROM tenant ORDER BY id ASC LIMIT 20 OFFSET 1000",
		"tenants sort name": "EXPLAIN SELECT id, name FROM tenant ORDER BY name ASC, id ASC LIMIT 20 OFFSET 0",
		"tenants count":     "EXPLAIN SELECT COUNT(*) FROM tenant WHERE (name LIKE '%explain-19%' ESCAPE '!' OR id = 19)",
	}
	keys := make([]string, 0, len(queries))
	for k := range queries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		rows, err := st.DB.Query(queries[k])
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			line := make([]string, 0, len(cols))
			for i, c := range cols {
				switch c {
				case "type", "key", "rows", "Extra", "possible_keys":
					if b, ok := vals[i].([]byte); ok {
						line = append(line, c+"="+string(b))
					} else {
						line = append(line, fmt.Sprintf("%s=%v", c, vals[i]))
					}
				}
			}
			t.Logf("EXPLAIN %-18s %s", k, strings.Join(line, " "))
		}
		rows.Close()
	}
}
