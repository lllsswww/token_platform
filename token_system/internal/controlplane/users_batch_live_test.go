//go:build live

package controlplane

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// GET /iam/users used to run two extra queries per listed user (roles and
// bindings) plus one for the identity provider. The list is now assembled with
// a fixed number of queries; this test counts the SELECTs the server runs for
// the list with few and with many users and checks the rows are still right.
// The Com_select counter is per session and the store is limited to a single
// connection, so the count is exact even while other tests use the server.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13331)/ub?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/controlplane -run UsersListQueryCount -v
func comSelect(t *testing.T, db *sql.DB) int {
	t.Helper()
	var name string
	var v int
	if err := db.QueryRow("SHOW SESSION STATUS LIKE 'Com_select'").Scan(&name, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestUsersListQueryCount(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	// One connection, so the session counter sees every query of the server and
	// nothing else (other tests share the MySQL server and run in parallel).
	st.DB.SetMaxOpenConns(1)
	ident := auth.Identity{
		User:         auth.UserInfo{ID: 1, Name: "root", EmailStatus: "verified"},
		Roles:        []string{"platform_admin"},
		Capabilities: []string{"iam.read"},
		DataScope:    auth.DataScope{Type: "platform"},
	}
	s := &Server{Auth: &stubAuth{name: "root", password: "secret1", ident: ident}, Sessions: auth.NewMemoryStore(time.Hour), Store: st}
	r := s.Engine()
	cks := loginEntry(t, r, "root", "secret1", "console")
	get := func(path string) map[string]any {
		t.Helper()
		w := doJSON(r, http.MethodGet, path, "", cks)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return body
	}

	tenantID, err := st.CreateTenant(store.Tenant{Name: "ub-tenant", Status: store.TenantActive, BillingCycle: "monthly", MeteringWindow: "hourly", SettlementCurrency: "CNY", BillingMode: store.TenantPrepaid})
	if err != nil {
		t.Fatal(err)
	}
	idp, err := st.CreateIdP(store.AuthIdP{Name: "ub-idp", Type: "ldap", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	roleRes, err := st.DB.Exec(`INSERT INTO admin_role (code, name, status) VALUES ('ub-role', 'ub role', 'active')`)
	if err != nil {
		t.Fatal(err)
	}
	roleID, _ := roleRes.LastInsertId()

	// the first four users cover each case; seed adds the rest in bulk
	mk := func(name string) int64 {
		id, err := st.CreateAdminUser(name, "hash", "active")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	mk("ub-a-plain")
	withRole := mk("ub-b-role")
	withBind := mk("ub-c-bind")
	viaIdP := mk("ub-d-idp")
	gone := mk("ub-e-gone-idp")
	if err := st.ReplaceUserRoles(withRole, []int64{roleID}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceUserBindings(withBind, []store.TenantBinding{{TenantID: tenantID, RoleCode: "tenant_admin", IsDefault: true, Status: "active"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE admin_user SET idp_id = ? WHERE id = ?`, idp, viaIdP); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE admin_user SET idp_id = 999999 WHERE id = ?`, gone); err != nil {
		t.Fatal(err)
	}

	check := func(body map[string]any) {
		t.Helper()
		items, _ := body["items"].([]any)
		byName := map[string]map[string]any{}
		for _, it := range items {
			m := it.(map[string]any)
			byName[fmt.Sprint(m["name"])] = m
		}
		type want struct {
			source          string
			roles, bindings int
		}
		for name, w := range map[string]want{
			"ub-a-plain":    {"local", 0, 0},
			"ub-b-role":     {"local", 1, 0},
			"ub-c-bind":     {"local", 0, 1},
			"ub-d-idp":      {"ldap", 0, 0},
			"ub-e-gone-idp": {"oidc", 0, 0},
		} {
			m := byName[name]
			if m == nil {
				t.Fatalf("%s missing from the list", name)
			}
			if m["source"] != w.source {
				t.Errorf("%s: source %v, want %s", name, m["source"], w.source)
			}
			roles, rok := m["roles"].([]any)
			binds, bok := m["bindings"].([]any)
			if !rok || !bok {
				t.Fatalf("%s: roles/bindings must be arrays, got %T / %T", name, m["roles"], m["bindings"])
			}
			if len(roles) != w.roles || len(binds) != w.bindings {
				t.Errorf("%s: %d roles %d bindings, want %d / %d", name, len(roles), len(binds), w.roles, w.bindings)
			}
		}
	}

	measure := func(path string) int {
		before := comSelect(t, st.DB)
		body := get(path)
		check(body)
		// SHOW STATUS is not a SELECT, so the delta is the server's own SELECTs
		return comSelect(t, st.DB) - before
	}

	small := measure("/api/v1/iam/users")
	smallPaged := measure("/api/v1/iam/users?page=1&page_size=100")

	// grow the table 40-fold, all users plain except every 5th with the role
	if _, err := st.DB.Exec(`SET SESSION cte_max_recursion_depth = 10000`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO admin_user (name, status)
		WITH RECURSIVE seq (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < 200)
		SELECT CONCAT('ub-z-', LPAD(n, 4, '0')), 'active' FROM seq`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO admin_user_role (user_id, role_id)
		SELECT id, ? FROM admin_user WHERE name LIKE 'ub-z-%' AND MOD(id, 5) = 0`, roleID); err != nil {
		t.Fatal(err)
	}
	large := measure("/api/v1/iam/users")
	largePaged := measure("/api/v1/iam/users?page=1&page_size=100")

	t.Logf("SELECTs per request: unpaged 5 users=%d, 205 users=%d; paged 5 users=%d, 100-row page=%d", small, large, smallPaged, largePaged)
	if small != large {
		t.Errorf("unpaged user list runs %d SELECTs with 5 users and %d with 205: still per-user queries", small, large)
	}
	if smallPaged != largePaged {
		t.Errorf("paged user list runs %d SELECTs with 5 users and %d with a 100-row page: still per-user queries", smallPaged, largePaged)
	}
	if large > 6 {
		t.Errorf("unpaged user list runs %d SELECTs, want a handful (users + roles + bindings + idp)", large)
	}
}
