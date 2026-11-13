package compute

import (
	"database/sql"
	"database/sql/driver"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"token_system/internal/inventory"
)

// nopDriver accepts every statement and returns no rows, so the inventory
// handler can run end to end without a database.
type nopDriver struct{}

type nopConn struct{ execs *atomic.Int64 }

type nopStmt struct{ c *nopConn }

type nopRows struct{}

type nopTx struct{}

var nopExecs atomic.Int64

func init() { sql.Register("compute-nop", nopDriver{}) }

func (nopDriver) Open(string) (driver.Conn, error) { return &nopConn{execs: &nopExecs}, nil }

func (c *nopConn) Prepare(string) (driver.Stmt, error) { return &nopStmt{c: c}, nil }
func (c *nopConn) Close() error                        { return nil }
func (c *nopConn) Begin() (driver.Tx, error)           { return nopTx{}, nil }

func (nopTx) Commit() error   { return nil }
func (nopTx) Rollback() error { return nil }

func (s *nopStmt) Close() error  { return nil }
func (s *nopStmt) NumInput() int { return -1 }
func (s *nopStmt) Exec([]driver.Value) (driver.Result, error) {
	s.c.execs.Add(1)
	return driver.RowsAffected(1), nil
}
func (s *nopStmt) Query([]driver.Value) (driver.Rows, error) { return nopRows{}, nil }

func (nopRows) Columns() []string         { return []string{} }
func (nopRows) Close() error              { return nil }
func (nopRows) Next([]driver.Value) error { return io.EOF }

func inventoryAPI(t *testing.T, token string, allowUnauth bool) *httptest.Server {
	t.Helper()
	db, err := sql.Open("compute-nop", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	api := &HTTPAPI{
		Cluster:              "local",
		Inventory:            &inventory.DB{SQL: db},
		InventoryToken:       token,
		InventoryAllowUnauth: allowUnauth,
	}
	srv := httptest.NewServer(api.Mux())
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, method, url, auth, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

const reportBody = `{"cluster_ref":"c1","storage":[{"storage_class":"vast","protocol":"nfs","capacity_total_gb":10,"capacity_free_gb":5,"reachable":true}]}`

func TestInventoryRejectsMissingOrWrongToken(t *testing.T) {
	srv := inventoryAPI(t, "s3cret-token", false)
	url := srv.URL + "/v1/inventory"
	before := nopExecs.Load()
	for name, auth := range map[string]string{
		"no header":     "",
		"wrong token":   "Bearer nope",
		"empty bearer":  "Bearer ",
		"wrong scheme":  "Basic s3cret-token",
		"bare token":    "s3cret-token",
		"prefix of it":  "Bearer s3cret",
		"token + extra": "Bearer s3cret-token-extra",
	} {
		for _, method := range []string{http.MethodPost, http.MethodGet} {
			resp := do(t, method, url, auth, reportBody)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s %s: status %d, want 401", method, name, resp.StatusCode)
			}
			if resp.Header.Get("WWW-Authenticate") == "" {
				t.Errorf("%s %s: missing WWW-Authenticate", method, name)
			}
		}
	}
	if nopExecs.Load() != before {
		t.Fatalf("a rejected request must not reach the database (%d statements ran)", nopExecs.Load()-before)
	}
}

func TestInventoryAcceptsCorrectToken(t *testing.T) {
	srv := inventoryAPI(t, "s3cret-token", false)
	url := srv.URL + "/v1/inventory"
	before := nopExecs.Load()
	for _, auth := range []string{"Bearer s3cret-token", "bearer s3cret-token", "  Bearer   s3cret-token  "} {
		resp := do(t, http.MethodPost, url, auth, reportBody)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST with %q: status %d", auth, resp.StatusCode)
		}
	}
	if nopExecs.Load() == before {
		t.Fatal("an accepted report must reach the database")
	}
	if resp := do(t, http.MethodGet, url, "Bearer s3cret-token", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("GET with token: status %d", resp.StatusCode)
	}
}

func TestInventoryWithoutConfiguredTokenRejectsEverything(t *testing.T) {
	srv := inventoryAPI(t, "", false)
	url := srv.URL + "/v1/inventory"
	for _, auth := range []string{"", "Bearer ", "Bearer anything"} {
		if resp := do(t, http.MethodPost, url, auth, reportBody); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("POST %q with no configured token: status %d, want 401", auth, resp.StatusCode)
		}
	}
	if resp := do(t, http.MethodGet, url, "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET with no configured token: status %d, want 401", resp.StatusCode)
	}
}

func TestInventoryDevSwitchAllowsAnonymousOnlyWithoutToken(t *testing.T) {
	open := inventoryAPI(t, "", true)
	if resp := do(t, http.MethodPost, open.URL+"/v1/inventory", "", reportBody); resp.StatusCode != http.StatusOK {
		t.Fatalf("dev switch, no token: status %d, want 200", resp.StatusCode)
	}
	// A configured token always wins over the dev switch.
	both := inventoryAPI(t, "s3cret-token", true)
	if resp := do(t, http.MethodPost, both.URL+"/v1/inventory", "", reportBody); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token + dev switch, anonymous: status %d, want 401", resp.StatusCode)
	}
}

func TestOtherEndpointsAreNotAffectedByInventoryToken(t *testing.T) {
	srv := inventoryAPI(t, "s3cret-token", false)
	if resp := do(t, http.MethodGet, srv.URL+"/healthz", "", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz: status %d", resp.StatusCode)
	}
}

func TestBearerToken(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"Bearer abc", "abc", true},
		{"bearer abc", "abc", true},
		{"BEARER  abc ", "abc", true},
		{"Bearer", "", false},
		{"Bearer   ", "", false},
		{"Basic abc", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := bearerToken(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("bearerToken(%q) = %q,%v want %q,%v", c.in, got, ok, c.want, c.ok)
		}
	}
}
