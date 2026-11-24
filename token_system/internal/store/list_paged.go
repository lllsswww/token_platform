package store

import "strings"

// Paged variants of the console lists (batch 3A). Each one returns the page
// and the total number of rows matching the filters, and its unsorted order is
// exactly the order of the unpaged method it sits next to, so page 1 of an
// unsorted request is the head of the old full list.
//
// Search (q) is a case-insensitive substring match on the columns named in
// each function; sort keys come from a whitelist. Neither ever reaches the SQL
// text as caller input. `q` uses LIKE '%…%', which cannot use an index: it is
// a scan of the (small, admin-managed) table or of the tenant's rows.

var tenantSort = SortSpec{
	Columns: map[string]string{
		"id": "id", "name": "name", "status": "status", "created_at": "created_at",
	},
	Default:  "id ASC",
	Tiebreak: "id ASC",
}

// ListTenantsPage lists tenants. onlyID > 0 restricts the list to that tenant
// (a tenant-scoped session sees only itself).
func (s *Store) ListTenantsPage(p PageQuery, onlyID int64) ([]Tenant, int, error) {
	p = p.Norm()
	var clauses []string
	var args []any
	if onlyID > 0 {
		clauses = append(clauses, "id = ?")
		args = append(args, onlyID)
	}
	if c, a := searchClause(p.Q, "id", "name"); c != "" {
		clauses = append(clauses, c)
		args = append(args, a...)
	}
	if !p.From.IsZero() {
		clauses = append(clauses, "created_at >= ?")
		args = append(args, p.From)
	}
	if !p.To.IsZero() {
		clauses = append(clauses, "created_at < ?")
		args = append(args, p.To)
	}
	if p.OmitClosed {
		clauses = append(clauses, "status IN (?, ?)")
		args = append(args, TenantActive, TenantGracePeriod)
	}
	where := whereSQL(clauses)
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM tenant`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(tenantSelect+where+` ORDER BY `+tenantSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Tenant, 0, limit)
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

var adminUserSort = SortSpec{
	Columns: map[string]string{
		"id": "id", "name": "name", "status": "status", "created_at": "created_at",
	},
	Default:  "id ASC",
	Tiebreak: "id ASC",
}

// ListAdminUsersPage lists users; q matches name, email, display name, phone.
func (s *Store) ListAdminUsersPage(p PageQuery) ([]AdminUser, int, error) {
	p = p.Norm()
	c, args := searchClause(p.Q, "id", "name", "email", "display_name", "phone")
	where := whereSQL([]string{c})
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM admin_user`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`SELECT `+adminUserCols+`, created_at FROM admin_user`+where+
		` ORDER BY `+adminUserSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]AdminUser, 0, limit)
	for rows.Next() {
		u, err := scanAdminUserRecord(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, u)
	}
	return out, total, rows.Err()
}

var channelSort = SortSpec{
	Columns: map[string]string{
		"id": "id", "name": "name", "status": "status", "provider_code": "provider_code", "created_at": "created_at",
	},
	Default:  "id ASC",
	Tiebreak: "id ASC",
}

// ListChannelsPage lists channels; q matches name, provider code and base URL.
func (s *Store) ListChannelsPage(p PageQuery) ([]Channel, int, error) {
	p = p.Norm()
	c, args := searchClause(p.Q, "id", "name", "provider_code", "base_url")
	where := whereSQL([]string{c})
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM channel`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`SELECT `+channelColumns+` FROM channel`+where+
		` ORDER BY `+channelSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Channel, 0, limit)
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, ch)
	}
	return out, total, rows.Err()
}

var routeSort = SortSpec{
	Columns: map[string]string{
		"id": "r.id", "public_model": "r.public_model", "upstream_model": "r.upstream_model",
		"channel": "c.name", "status": "r.status", "weight": "r.weight", "created_at": "r.created_at",
	},
	Default:  "r.public_model ASC, r.id ASC",
	Tiebreak: "r.id ASC",
}

// ListRoutesPage lists model mappings; q matches the public model, upstream
// model and channel name.
func (s *Store) ListRoutesPage(p PageQuery) ([]ModelRoute, int, error) {
	p = p.Norm()
	c, args := searchClause(p.Q, "r.id", "r.public_model", "r.upstream_model", "c.name")
	where := whereSQL([]string{c})
	const from = ` FROM model_route r JOIN channel c ON c.id = r.channel_id`
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`SELECT `+routeJoinCols+from+where+
		` ORDER BY `+routeSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ModelRoute, 0, limit)
	for rows.Next() {
		m, err := scanRoute(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

var poolSort = SortSpec{
	Columns: map[string]string{
		"id": "p.id", "name": "p.name", "cluster_ref": "p.cluster_ref", "gpu_type": "p.gpu_type",
		"capacity": "p.capacity", "status": "p.status", "created_at": "p.created_at",
	},
	Default:  "p.id ASC",
	Tiebreak: "p.id ASC",
}

// ListComputePoolsPage lists compute pools; q matches name, cluster and GPU model.
func (s *Store) ListComputePoolsPage(p PageQuery) ([]ComputePool, int, error) {
	p = p.Norm()
	c, args := searchClause(p.Q, "p.id", "p.name", "p.cluster_ref", "p.gpu_type")
	where := whereSQL([]string{c})
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM compute_pool p`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`
		SELECT p.id, p.name, p.cluster_ref, p.gpu_type, p.capacity, IFNULL(p.idle_ttl_sec, 0), p.status, p.created_at, p.updated_at,
		       IFNULL((
		         SELECT SUM(i.gpu_count) FROM compute_instance i
		         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
		       ), 0)
		FROM compute_pool p`+where+` ORDER BY `+poolSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ComputePool, 0, limit)
	for rows.Next() {
		pool, err := scanPool(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, pool)
	}
	return out, total, rows.Err()
}

var instanceSort = SortSpec{
	Columns: map[string]string{
		"instance_id": "i.instance_id", "model": "i.model", "status": "i.status", "gpu_count": "i.gpu_count",
		"pool": "p.name", "created_at": "i.created_at",
	},
	Default:  "i.created_at DESC, i.instance_id DESC",
	Tiebreak: "i.instance_id ASC",
}

// ListComputeInstancesPage lists instances with the pool/model/status filters
// of ListComputeInstances; q matches instance id, model and pool name.
func (s *Store) ListComputeInstancesPage(f ComputeInstanceQuery, p PageQuery) ([]ComputeInstance, int, error) {
	p = p.Norm()
	var clauses []string
	var args []any
	if f.PoolID > 0 {
		clauses = append(clauses, "i.pool_id = ?")
		args = append(args, f.PoolID)
	}
	if m := strings.TrimSpace(f.Model); m != "" {
		clauses = append(clauses, "i.model = ?")
		args = append(args, m)
	}
	if st := strings.TrimSpace(f.Status); st != "" {
		clauses = append(clauses, "i.status = ?")
		args = append(args, st)
	}
	if c, a := searchClause(p.Q, "", "i.instance_id", "i.model", "p.name"); c != "" {
		clauses = append(clauses, c)
		args = append(args, a...)
	}
	where := whereSQL(clauses)
	const from = ` FROM compute_instance i JOIN compute_pool p ON p.id = i.pool_id`
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`
		SELECT i.instance_id, i.pool_id, p.name, p.gpu_type, i.model, i.status, i.gpu_count, i.node_name,
		       i.started_at, i.released_at, i.last_active_at, i.created_at, i.updated_at`+from+where+
		` ORDER BY `+instanceSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]ComputeInstance, 0, limit)
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

var tokenSort = SortSpec{
	Columns: map[string]string{
		"id": "t.id", "name": "t.name", "status": "t.status", "tenant": "n.name",
		"created_at": "t.created_at", "last_used_at": "t.last_used_at", "expire_at": "t.expire_at",
	},
	Default:  "t.id DESC",
	Tiebreak: "t.id DESC",
}

// ListTokensPage is ListTokensOwned with paging; q matches the key name, its
// visible prefix and the tenant name.
func (s *Store) ListTokensPage(status string, tenantID, ownerUserID int64, p PageQuery) ([]Token, int, error) {
	p = p.Norm()
	var clauses []string
	var args []any
	if _, ok := tokenStatusFilter[status]; ok {
		clauses = append(clauses, "t.status = ?")
		args = append(args, status)
	} else {
		clauses = append(clauses, "t.status <> 'revoked'")
	}
	if tenantID > 0 {
		clauses = append(clauses, "t.tenant_id = ?")
		args = append(args, tenantID)
	}
	if ownerUserID > 0 {
		clauses = append(clauses, "t.user_id = ?")
		args = append(args, ownerUserID)
	}
	if c, a := searchClause(p.Q, "t.id", "t.name", "t.token_prefix", "n.name"); c != "" {
		clauses = append(clauses, c)
		args = append(args, a...)
	}
	where := whereSQL(clauses)
	const from = ` FROM token t JOIN tenant n ON n.id = t.tenant_id`
	var total int
	if err := s.DB.QueryRow(`SELECT COUNT(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := p.LimitOffset()
	rows, err := s.DB.Query(`SELECT `+tokenSelectCols+from+where+
		` ORDER BY `+tokenSort.OrderBy(p)+` LIMIT ? OFFSET ?`,
		append(append([]any{}, args...), limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Token, 0, limit)
	for rows.Next() {
		tok, err := scanToken(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, tok)
	}
	return out, total, rows.Err()
}
