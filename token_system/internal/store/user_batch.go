package store

import "strings"

// Batch loaders for the user list. The list used to ask for every user's roles,
// tenant bindings and identity provider one user at a time (three queries per
// row); these take all the users of a page at once. Rows come back in the same
// order as the single-user loaders ListUserRolesDetailed and
// ListBindingsDetailed, so a user's entry is identical either way.

// batchChunk bounds the IN (...) list of one query.
const batchChunk = 500

func inPlaceholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func chunkIDs(ids []int64) [][]int64 {
	var out [][]int64
	for len(ids) > 0 {
		n := len(ids)
		if n > batchChunk {
			n = batchChunk
		}
		out = append(out, ids[:n])
		ids = ids[n:]
	}
	return out
}

func idArgs(ids []int64) []any {
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return args
}

// ListUserRolesDetailedMany returns the roles of each given user (by user id).
// A user without roles has no entry.
func (s *Store) ListUserRolesDetailedMany(userIDs []int64) (map[int64][]AdminRole, error) {
	out := make(map[int64][]AdminRole, len(userIDs))
	for _, ids := range chunkIDs(userIDs) {
		rows, err := s.DB.Query(`
			SELECT ur.user_id, r.id, r.code, r.name, r.status
			FROM admin_role r
			JOIN admin_user_role ur ON ur.role_id = r.id
			WHERE ur.user_id IN (`+inPlaceholders(len(ids))+`)
			ORDER BY ur.user_id ASC, r.id ASC`, idArgs(ids)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid int64
			var r AdminRole
			if err := rows.Scan(&uid, &r.ID, &r.Code, &r.Name, &r.Status); err != nil {
				rows.Close()
				return nil, err
			}
			out[uid] = append(out[uid], r)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ListBindingsDetailedMany returns the tenant bindings of each given user.
func (s *Store) ListBindingsDetailedMany(userIDs []int64) (map[int64][]TenantBinding, error) {
	out := make(map[int64][]TenantBinding, len(userIDs))
	for _, ids := range chunkIDs(userIDs) {
		rows, err := s.DB.Query(`
			SELECT b.user_id, b.tenant_id, t.name, b.role_code, b.is_default, b.status, b.created_at, b.updated_at
			FROM user_tenant_binding b
			JOIN tenant t ON t.id = b.tenant_id
			WHERE b.user_id IN (`+inPlaceholders(len(ids))+`)
			ORDER BY b.user_id ASC, b.is_default DESC, b.tenant_id ASC`, idArgs(ids)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var b TenantBinding
			var def int
			if err := rows.Scan(&b.UserID, &b.TenantID, &b.TenantName, &b.RoleCode, &def, &b.Status, &b.CreatedAt, &b.UpdatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			b.IsDefault = def != 0
			out[b.UserID] = append(out[b.UserID], b)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// IdPTypes returns the type of each given identity provider (id -> type). An
// id that no longer exists has no entry.
func (s *Store) IdPTypes(idpIDs []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(idpIDs))
	for _, ids := range chunkIDs(idpIDs) {
		rows, err := s.DB.Query(`SELECT id, type FROM auth_idp WHERE id IN (`+inPlaceholders(len(ids))+`)`, idArgs(ids)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var typ string
			if err := rows.Scan(&id, &typ); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = typ
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
