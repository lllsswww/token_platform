//go:build live

package store

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"token_system/internal/testdb"
)

// The batch loaders must return exactly what the per-user loaders return, for
// users with and without roles / bindings and across the chunk boundary.
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13331)/ub?parseTime=true&multiStatements=true&loc=Local'
//	go test -tags live ./internal/store -run UserBatch -v
func TestUserBatchLoadersMatchSingle(t *testing.T) {
	s, err := Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.Migrate(); err != nil {
		t.Fatal(err)
	}
	const n = batchChunk*2 + 37 // three chunks
	ctx := context.Background()
	conn, err := s.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%v\n%s", err, q)
		}
	}
	seq := fmt.Sprintf("WITH RECURSIVE seq (n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM seq WHERE n < %d) ", n)
	exec("SET SESSION cte_max_recursion_depth = 100000")
	exec(`INSERT INTO admin_user (name, status) ` + seq + `SELECT CONCAT('ub-u-', n), 'active' FROM seq`)
	exec(`INSERT INTO admin_role (code, name, status) VALUES ('ub-r1', 'r1', 'active'), ('ub-r2', 'r2', 'active')`)
	exec(`INSERT INTO tenant (name) VALUES ('ub-t1'), ('ub-t2')`)
	// every 2nd user has role 1, every 3rd role 2 (so some have both, some none)
	exec(`INSERT INTO admin_user_role (user_id, role_id)
		SELECT u.id, (SELECT id FROM admin_role WHERE code = 'ub-r1') FROM admin_user u WHERE u.name LIKE 'ub-u-%' AND SUBSTRING(u.name, 6) % 2 = 0`)
	exec(`INSERT INTO admin_user_role (user_id, role_id)
		SELECT u.id, (SELECT id FROM admin_role WHERE code = 'ub-r2') FROM admin_user u WHERE u.name LIKE 'ub-u-%' AND SUBSTRING(u.name, 6) % 3 = 0`)
	// every 4th user is bound to t2 (default) and t1; every 5th to t1 only
	exec(`INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default)
		SELECT u.id, (SELECT id FROM tenant WHERE name = 'ub-t2'), 'tenant_admin', 1 FROM admin_user u WHERE u.name LIKE 'ub-u-%' AND SUBSTRING(u.name, 6) % 4 = 0`)
	exec(`INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default)
		SELECT u.id, (SELECT id FROM tenant WHERE name = 'ub-t1'), 'tenant_admin', 0 FROM admin_user u WHERE u.name LIKE 'ub-u-%' AND SUBSTRING(u.name, 6) % 4 = 0`)
	exec(`INSERT INTO user_tenant_binding (user_id, tenant_id, role_code, is_default)
		SELECT u.id, (SELECT id FROM tenant WHERE name = 'ub-t1'), 'tenant_member', 1 FROM admin_user u WHERE u.name LIKE 'ub-u-%' AND SUBSTRING(u.name, 6) % 5 = 0 AND SUBSTRING(u.name, 6) % 4 <> 0`)

	rows, err := s.DB.Query(`SELECT id FROM admin_user WHERE name LIKE 'ub-u-%' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	if len(ids) != n {
		t.Fatalf("seeded %d users, want %d", len(ids), n)
	}

	roles, err := s.ListUserRolesDetailedMany(ids)
	if err != nil {
		t.Fatal(err)
	}
	binds, err := s.ListBindingsDetailedMany(ids)
	if err != nil {
		t.Fatal(err)
	}
	var withRoles, withBinds int
	for _, id := range ids {
		wantRoles, err := s.ListUserRolesDetailed(id)
		if err != nil {
			t.Fatal(err)
		}
		wantBinds, err := s.ListBindingsDetailed(id)
		if err != nil {
			t.Fatal(err)
		}
		// users without rows have no entry in the map; the single loaders return an empty slice
		if len(wantRoles) == 0 && len(roles[id]) != 0 || len(wantRoles) != 0 && !reflect.DeepEqual(roles[id], wantRoles) {
			t.Fatalf("user %d roles: batch %v, single %v", id, roles[id], wantRoles)
		}
		if len(wantBinds) == 0 && len(binds[id]) != 0 || len(wantBinds) != 0 && !reflect.DeepEqual(binds[id], wantBinds) {
			t.Fatalf("user %d bindings: batch %v, single %v", id, binds[id], wantBinds)
		}
		if len(wantRoles) > 0 {
			withRoles++
		}
		if len(wantBinds) > 0 {
			withBinds++
		}
	}
	if withRoles == 0 || withRoles == n || withBinds == 0 || withBinds == n {
		t.Fatalf("seed is not mixed: %d users with roles, %d with bindings, of %d", withRoles, withBinds, n)
	}

	// empty input and unknown ids are fine
	if m, err := s.ListUserRolesDetailedMany(nil); err != nil || len(m) != 0 {
		t.Fatalf("empty roles: %v %v", m, err)
	}
	if m, err := s.ListBindingsDetailedMany([]int64{-1}); err != nil || len(m) != 0 {
		t.Fatalf("unknown bindings: %v %v", m, err)
	}

	a, err := s.CreateIdP(AuthIdP{Name: "ub-idp-a", Type: "oidc", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateIdP(AuthIdP{Name: "ub-idp-b", Type: "ldap", Status: "enabled"})
	if err != nil {
		t.Fatal(err)
	}
	types, err := s.IdPTypes([]int64{a, b, a, 999999})
	if err != nil {
		t.Fatal(err)
	}
	if types[a] != "oidc" || types[b] != "ldap" || len(types) != 2 {
		t.Fatalf("IdPTypes: %v", types)
	}
	if m, err := s.IdPTypes(nil); err != nil || len(m) != 0 {
		t.Fatalf("empty IdPTypes: %v %v", m, err)
	}
}
