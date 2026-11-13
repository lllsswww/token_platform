package controlplane

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/redis/go-redis/v9"
)

// usumDriver answers the usage_event aggregate queries with fixed rows and
// records every query, so the HTTP layer (scoping, cache, bucket filling,
// error handling) is checked without a MySQL server.
type usumDriver struct{}

type usumConn struct{}

type usumStmt struct{ query string }

type usumRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

type usumCall struct {
	query string
	args  []driver.Value
}

var (
	usumMu    sync.Mutex
	usumCalls []usumCall
	usumFail  bool
)

func init() { sql.Register("cp-usum-canned", usumDriver{}) }

func (usumDriver) Open(string) (driver.Conn, error) { return usumConn{}, nil }

func (usumConn) Prepare(q string) (driver.Stmt, error) { return usumStmt{query: q}, nil }
func (usumConn) Close() error                          { return nil }
func (usumConn) Begin() (driver.Tx, error)             { return nil, io.ErrUnexpectedEOF }

func (usumStmt) Close() error  { return nil }
func (usumStmt) NumInput() int { return -1 }
func (usumStmt) Exec([]driver.Value) (driver.Result, error) {
	return driver.RowsAffected(0), nil
}

var usumGroupCols = []string{"k", "tenant_id", "tenant_name", "n", "prompt", "completion", "total"}

func (s usumStmt) Query(args []driver.Value) (driver.Rows, error) {
	q := strings.Join(strings.Fields(s.query), " ")
	usumMu.Lock()
	usumCalls = append(usumCalls, usumCall{query: q, args: append([]driver.Value(nil), args...)})
	fail := usumFail
	usumMu.Unlock()
	if fail {
		return nil, &mysqlLikeError{}
	}
	switch {
	case !strings.Contains(q, "GROUP BY"):
		// Totals: 100 requests, 600 prompt, 400 completion, 1000 total tokens.
		return &usumRows{cols: []string{"n", "prompt", "completion", "total"},
			rows: [][]driver.Value{{int64(100), int64(600), int64(400), int64(1000)}}}, nil
	case strings.Contains(q, "DATE_FORMAT"):
		return &usumRows{cols: usumGroupCols, rows: [][]driver.Value{
			{"2026-11-11", int64(0), "", int64(60), int64(300), int64(200), int64(500)},
			{"2026-11-13", int64(0), "", int64(40), int64(300), int64(200), int64(500)},
		}}, nil
	case strings.Contains(q, "GROUP BY e.model"):
		return &usumRows{cols: usumGroupCols, rows: [][]driver.Value{
			{"gpt-a", int64(0), "", int64(50), int64(300), int64(200), int64(500)},
			{"gpt-b", int64(0), "", int64(30), int64(180), int64(120), int64(300)},
		}}, nil
	case strings.Contains(q, "GROUP BY e.tenant_id"):
		return &usumRows{cols: usumGroupCols, rows: [][]driver.Value{
			{"7", int64(7), "Acme", int64(70), int64(420), int64(280), int64(700)},
			{"8", int64(8), "", int64(10), int64(60), int64(40), int64(100)},
		}}, nil
	}
	return &usumRows{cols: []string{}}, nil
}

type mysqlLikeError struct{}

func (*mysqlLikeError) Error() string {
	return `Error 1146: Table 'token_gateway.usage_event' doesn't exist (dial tcp 10.0.0.9:3306)`
}

func (r *usumRows) Columns() []string { return r.cols }
func (r *usumRows) Close() error      { return nil }
func (r *usumRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func usumReset() {
	usumMu.Lock()
	usumCalls = nil
	usumFail = false
	usumMu.Unlock()
}

func usumCount() int {
	usumMu.Lock()
	defer usumMu.Unlock()
	return len(usumCalls)
}

var usumNow = time.Date(2026, 11, 13, 4, 30, 20, 0, time.UTC)

type usumResp struct {
	Code   int
	Header http.Header
	Body   usageSummaryBody
	Raw    string
}

// usumServer builds a server on the canned driver and returns a getter that
// logs in once with the given identity. rdb may be nil.
func usumServer(t *testing.T, ident auth.Identity, rdb *redis.Client) (*Server, func(qs string) usumResp) {
	t.Helper()
	usumReset()
	db, err := sql.Open("cp-usum-canned", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &Server{
		Auth:     &stubAuth{name: "u", password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Store:    &store.Store{DB: db},
		Redis:    rdb,
		clock:    func() time.Time { return usumNow },
	}
	r := s.Engine()
	entry := "console"
	if ident.DataScope.Type == "tenant" {
		entry = "portal"
	}
	cks := loginEntry(t, r, "u", "secret1", entry)
	return s, func(qs string) usumResp {
		w := doJSON(r, http.MethodGet, "/api/v1/usage/summary?"+qs, "", cks)
		out := usumResp{Code: w.Code, Header: w.Header(), Raw: w.Body.String()}
		_ = json.Unmarshal(w.Body.Bytes(), &out.Body)
		return out
	}
}

func platformIdent() auth.Identity {
	return auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "u", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"usage.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
}

func tenantIdent(id int64, roles ...string) auth.Identity {
	if len(roles) == 0 {
		roles = []string{"tenant_admin"}
	}
	return auth.Identity{
		User:         auth.UserInfo{ID: 42, Name: "u", EmailStatus: "verified"},
		Roles:        roles,
		Capabilities: []string{"usage.read"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &id},
	}
}

func lastCall(t *testing.T, contains string) usumCall {
	t.Helper()
	usumMu.Lock()
	defer usumMu.Unlock()
	for i := len(usumCalls) - 1; i >= 0; i-- {
		if strings.Contains(usumCalls[i].query, contains) {
			return usumCalls[i]
		}
	}
	t.Fatalf("no query containing %q: %v", contains, usumCalls)
	return usumCall{}
}

func TestUsageSummaryDayFillsEveryLocalDay(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	// 2026-11-10T16:00Z is local midnight of 11-11 in UTC+8; now is 12:30 local on 11-13.
	qs := url.Values{"group": {"day"}, "from": {"2026-11-10T16:00:00Z"}, "tz_offset": {"480"}}
	resp := get(qs.Encode())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	b := resp.Body
	if len(b.Items) != 3 {
		t.Fatalf("want 3 local days, got %+v", b.Items)
	}
	want := []struct {
		key, label string
		n          int64
	}{{"2026-11-11", "11/11", 60}, {"2026-11-12", "11/12", 0}, {"2026-11-13", "11/13", 40}}
	var sum int64
	for i, w := range want {
		it := b.Items[i]
		if it.Key != w.key || it.Label != w.label || it.Requests != w.n {
			t.Fatalf("bucket %d = %+v, want %+v", i, it, w)
		}
		sum += it.Requests
	}
	if b.Totals.Requests != 100 || b.Totals.PromptTokens != 600 || b.Totals.CompletionTokens != 400 || b.Totals.TotalTokens != 1000 {
		t.Fatalf("totals %+v", b.Totals)
	}
	if sum != b.Totals.Requests {
		t.Fatalf("buckets sum %d != totals %d", sum, b.Totals.Requests)
	}
	if b.TZOffsetMin != 480 || b.From != "2026-11-10T16:00:00Z" || b.To != "2026-11-13T04:31:00Z" {
		t.Fatalf("echoed window %s .. %s tz %d (to must be rounded up to the minute)", b.From, b.To, b.TZOffsetMin)
	}
	// The offset is the first argument of the bucket query.
	call := lastCall(t, "DATE_FORMAT")
	if call.args[0] != int64(480) {
		t.Fatalf("tz arg = %v", call.args[0])
	}
	if !strings.Contains(call.query, "e.status_code >= 200 AND e.status_code < 400") || !strings.Contains(call.query, "e.usage_incomplete = 0") {
		t.Fatalf("not restricted to billable successful calls: %s", call.query)
	}
}

func TestUsageSummaryHourBuckets(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	qs := url.Values{"group": {"hour"}, "from": {"2026-11-12T05:00:00Z"}}
	resp := get(qs.Encode())
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	// 05:00 yesterday .. 04:31 today, UTC: 24 hourly buckets (05..04) plus the open 04:00 hour is the last.
	first, last := resp.Body.Items[0], resp.Body.Items[len(resp.Body.Items)-1]
	if first.Key != "2026-11-12T05" || last.Key != "2026-11-13T04" || first.Label != "05:00" {
		t.Fatalf("first %+v last %+v (n=%d)", first, last, len(resp.Body.Items))
	}
	if len(resp.Body.Items) != 24 {
		t.Fatalf("want 24 buckets, got %d", len(resp.Body.Items))
	}
}

func TestUsageSummaryModelAndTenantRankingWithOthers(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	resp := get("group=model&limit=2")
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	b := resp.Body
	if len(b.Items) != 2 || b.Items[0].Label != "gpt-a" || b.Items[0].TotalTokens != 500 {
		t.Fatalf("items %+v", b.Items)
	}
	// totals 1000 tokens / 100 requests, top two cover 800 / 80.
	if b.Others == nil || b.Others.TotalTokens != 200 || b.Others.Requests != 20 || b.Others.Label != "其他" {
		t.Fatalf("others %+v", b.Others)
	}
	if lastCall(t, "GROUP BY e.model").args[len(lastCall(t, "GROUP BY e.model").args)-1] != int64(2) {
		t.Fatalf("limit not passed: %v", lastCall(t, "GROUP BY e.model").args)
	}

	resp = get("group=tenant")
	b = resp.Body
	if len(b.Items) != 2 || b.Items[0].Label != "Acme" || b.Items[0].TenantID != 7 {
		t.Fatalf("tenant items %+v", b.Items)
	}
	if b.Items[1].Label != "租户 #8" {
		t.Fatalf("a tenant without a name must still be labelled, got %q", b.Items[1].Label)
	}
	if b.Others == nil || b.Others.Requests != 20 {
		t.Fatalf("tenant others %+v", b.Others)
	}
}

func TestUsageSummaryDayHasNoRemainder(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	resp := get("group=day&from=2026-11-12T00:00:00Z")
	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resp.Raw), &probe); err != nil {
		t.Fatal(err)
	}
	if _, has := probe["others"]; has {
		t.Fatalf("day summaries have no remainder: %s", resp.Raw)
	}
}

func TestUsageSummaryTenantAccountOnlySeesItsOwnTenant(t *testing.T) {
	_, get := usumServer(t, tenantIdent(7), nil)
	// Asking for somebody else's tenant is refused outright.
	if resp := get("group=model&tenant_id=9"); resp.Code != http.StatusForbidden {
		t.Fatalf("foreign tenant_id: status %d %s", resp.Code, resp.Raw)
	}
	if usumCount() != 0 {
		t.Fatalf("refused request still reached the database: %v", usumCalls)
	}
	resp := get("group=model")
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	call := lastCall(t, "GROUP BY e.model")
	if !strings.Contains(call.query, "e.tenant_id = ?") || call.args[0] != int64(7) {
		t.Fatalf("not scoped to tenant 7: %s %v", call.query, call.args)
	}
	// Asking for its own tenant is fine.
	if resp := get("group=model&tenant_id=7"); resp.Code != http.StatusOK {
		t.Fatalf("own tenant_id: status %d", resp.Code)
	}
}

func TestUsageSummaryMemberAccountOnlySeesOwnTokens(t *testing.T) {
	_, get := usumServer(t, tenantIdent(7, "tenant_user"), nil)
	resp := get("group=day")
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	call := lastCall(t, "DATE_FORMAT")
	if !strings.Contains(call.query, "LEFT JOIN token tk") || !strings.Contains(call.query, "tk.user_id = ?") {
		t.Fatalf("member summary must be limited to its own tokens: %s", call.query)
	}
	found := false
	for _, a := range call.args {
		if a == int64(42) {
			found = true
		}
	}
	if !found {
		t.Fatalf("owner id 42 not in args %v", call.args)
	}
}

func TestUsageSummaryNeedsUsageRead(t *testing.T) {
	ident := platformIdent()
	ident.Capabilities = []string{"tenant.read"}
	_, get := usumServer(t, ident, nil)
	if resp := get("group=day"); resp.Code != http.StatusForbidden {
		t.Fatalf("status %d", resp.Code)
	}
	if usumCount() != 0 {
		t.Fatal("database touched without the capability")
	}
}

func TestUsageSummaryRejectsBadParameters(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	cases := map[string]string{
		"unknown group":       "group=week",
		"bad tz":              "group=day&tz_offset=abc",
		"tz out of range":     "group=day&tz_offset=900",
		"bad limit":           "group=model&limit=0",
		"bad from":            "group=day&from=yesterday",
		"from after to":       "group=day&from=2026-11-12T00:00:00Z&to=2026-11-11T00:00:00Z",
		"hour over 8 days":    "group=hour&from=2026-11-01T00:00:00Z",
		"day over 93 days":    "group=day&from=2026-06-01T00:00:00Z",
		"negative tenant id":  "group=day&tenant_id=-1",
		"from equals to":      "group=day&from=2026-11-13T04:30:00Z&to=2026-11-13T04:30:00Z",
		"window after now":    "group=day&from=2026-12-01T00:00:00Z&to=2026-12-02T00:00:00Z",
		"non numeric tenant":  "group=day&tenant_id=x",
		"limit not a number":  "group=model&limit=ten",
		"tz offset fraction":  "group=day&tz_offset=1.5",
		"empty window by tz":  "group=day&from=2026-11-13T04:31:00Z",
		"reversed with limit": "group=model&from=2026-11-13T05:00:00Z&to=2026-11-13T04:00:00Z",
	}
	for name, qs := range cases {
		resp := get(qs)
		if resp.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d %s", name, resp.Code, resp.Raw)
		}
	}
	if n := usumCount(); n != 0 {
		t.Fatalf("invalid requests must not query the database, saw %d queries", n)
	}
	resp := get("group=week")
	var e struct{ Code string }
	_ = json.Unmarshal([]byte(resp.Raw), &e)
	if e.Code != "INVALID_FILTER" {
		t.Fatalf("code = %q", e.Code)
	}
}

func TestUsageSummaryDefaultWindowIsSevenDays(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	resp := get("")
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d %s", resp.Code, resp.Raw)
	}
	if resp.Body.Group != "day" || resp.Body.To != "2026-11-13T04:31:00Z" || resp.Body.From != "2026-11-06T04:31:00Z" {
		t.Fatalf("defaults: %s %s .. %s", resp.Body.Group, resp.Body.From, resp.Body.To)
	}
}

func TestUsageSummaryServesFromCacheWithoutQueryingAgain(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	first := get("group=model")
	if first.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("first call X-Cache = %q", first.Header.Get("X-Cache"))
	}
	queries := usumCount()
	if queries == 0 {
		t.Fatal("first call did not query")
	}
	second := get("group=model")
	if second.Header.Get("X-Cache") != "HIT" {
		t.Fatalf("second call X-Cache = %q", second.Header.Get("X-Cache"))
	}
	if usumCount() != queries {
		t.Fatalf("cache hit queried the database again: %d -> %d", queries, usumCount())
	}
	if first.Raw != second.Raw {
		t.Fatal("a cache hit must return the same body")
	}
	// A different group, limit or window is a different entry.
	if get("group=model&limit=3").Header.Get("X-Cache") != "MISS" || get("group=tenant").Header.Get("X-Cache") != "MISS" {
		t.Fatal("different parameters shared a cache entry")
	}
	if get("group=model&tz_offset=60").Header.Get("X-Cache") != "MISS" {
		t.Fatal("different tz_offset shared a cache entry")
	}
}

func TestUsageSummaryCacheExpiresAfterTTL(t *testing.T) {
	now := usumNow
	var mu sync.Mutex
	s, get := usumServer(t, platformIdent(), nil)
	s.clock = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	advance := func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }

	// Pin the window so that only the TTL decides, not the minute rounding.
	pinned := "group=model&from=2026-11-06T00:00:00Z&to=2026-11-13T04:31:00Z"
	get(pinned)
	mid := usumCount()
	advance(30 * time.Second)
	if get(pinned).Header.Get("X-Cache") != "HIT" || usumCount() != mid {
		t.Fatal("entry should still be fresh after 30s")
	}
	advance(usageSummaryTTL)
	if get(pinned).Header.Get("X-Cache") != "MISS" || usumCount() == mid {
		t.Fatal("entry should have expired after the TTL")
	}
}

func TestUsageSummaryCacheNeverCrossesScopes(t *testing.T) {
	// Three callers (platform, tenant 7, tenant 8) share one cache, as they
	// would on one server; each must only ever be served its own scope.
	shared := &usageSummaryStore{mem: map[string]memEntry{}, inflight: map[string]*summaryCall{}, ttl: usageSummaryTTL, now: func() time.Time { return usumNow }}
	mk := func(ident auth.Identity) func(qs string) usumResp {
		s, get := usumServer(t, ident, nil)
		s.usageCacheOnce.Do(func() { s.usageCache = shared })
		return get
	}
	plat := mk(platformIdent())
	t7 := mk(tenantIdent(7))
	t8 := mk(tenantIdent(8))
	usumReset()
	plat("group=model")
	base := usumCount()
	if t7("group=model").Header.Get("X-Cache") != "MISS" {
		t.Fatal("tenant 7 was served the platform's cached summary")
	}
	if t8("group=model").Header.Get("X-Cache") != "MISS" {
		t.Fatal("tenant 8 was served tenant 7's cached summary")
	}
	if t7("group=model").Header.Get("X-Cache") != "HIT" {
		t.Fatal("tenant 7 should hit its own entry")
	}
	if usumCount() <= base {
		t.Fatal("the scoped requests did not query")
	}
}

func TestUsageSummaryWorksWhenRedisIsDown(t *testing.T) {
	// Nothing listens on port 1: every Redis call fails, the in-process cache takes over.
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 50 * time.Millisecond})
	defer rdb.Close()
	_, get := usumServer(t, platformIdent(), rdb)
	first := get("group=model")
	if first.Code != http.StatusOK {
		t.Fatalf("status %d %s", first.Code, first.Raw)
	}
	queries := usumCount()
	if get("group=model").Header.Get("X-Cache") != "HIT" || usumCount() != queries {
		t.Fatal("memory fallback did not serve the second call")
	}
}

func TestUsageSummaryConcurrentCallsQueryOnce(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := get("group=model"); r.Code != http.StatusOK {
				t.Errorf("status %d", r.Code)
			}
		}()
	}
	wg.Wait()
	// One summary is a totals query plus one group query.
	if n := usumCount(); n != 2 {
		t.Fatalf("8 concurrent identical calls ran %d queries, want 2", n)
	}
}

func TestUsageSummaryFailureIsNotCachedAndDoesNotLeak(t *testing.T) {
	_, get := usumServer(t, platformIdent(), nil)
	usumMu.Lock()
	usumFail = true
	usumMu.Unlock()
	resp := get("group=model")
	if resp.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", resp.Code)
	}
	for _, leak := range []string{"Error 1146", "usage_event", "dial tcp", "10.0.0.9"} {
		if strings.Contains(resp.Raw, leak) {
			t.Fatalf("response leaks %q: %s", leak, resp.Raw)
		}
	}
	if !strings.Contains(resp.Raw, "request_id") {
		t.Fatalf("error body has no request_id: %s", resp.Raw)
	}
	usumMu.Lock()
	usumFail = false
	usumMu.Unlock()
	ok := get("group=model")
	if ok.Code != http.StatusOK || ok.Header.Get("X-Cache") != "MISS" {
		t.Fatalf("after the outage: status %d X-Cache %q (a failure must not be cached)", ok.Code, ok.Header.Get("X-Cache"))
	}
}

func TestUsageSummaryMemoryCacheIsBounded(t *testing.T) {
	st := &usageSummaryStore{mem: map[string]memEntry{}, inflight: map[string]*summaryCall{}, ttl: time.Hour, now: time.Now}
	for i := 0; i < usageSummaryMemoryLimit*3; i++ {
		st.set(context.Background(), nil, fmt.Sprintf("key-%d", i), []byte("v"))
	}
	if len(st.mem) > usageSummaryMemoryLimit {
		t.Fatalf("cache grew to %d entries, limit %d", len(st.mem), usageSummaryMemoryLimit)
	}
}
