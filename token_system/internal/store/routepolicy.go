package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// RoutePolicy is one gateway_route_policy row. Empty pointers and strings inherit.
type RoutePolicy struct {
	ID               int64     `json:"id"`
	Scope            string    `json:"scope"`
	TenantID         int64     `json:"tenant_id,omitempty"`
	PublicModel      string    `json:"public_model,omitempty"`
	FailoverAttempts *int      `json:"failover_attempts,omitempty"`
	Sticky           string    `json:"sticky,omitempty"`
	Cache            string    `json:"cache,omitempty"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (s *Store) ListRoutePolicies() ([]RoutePolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, IFNULL(tenant_id, 0), IFNULL(public_model, ''), failover_attempts,
		       IFNULL(sticky, ''), IFNULL(cache, ''), status, created_at, updated_at
		FROM gateway_route_policy
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPolicies(rows)
}

func (s *Store) ListEnabledRoutePolicies() ([]RoutePolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, IFNULL(tenant_id, 0), IFNULL(public_model, ''), failover_attempts,
		       IFNULL(sticky, ''), IFNULL(cache, ''), status, created_at, updated_at
		FROM gateway_route_policy
		WHERE status = 'enabled'
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPolicies(rows)
}

func scanPolicies(rows *sql.Rows) ([]RoutePolicy, error) {
	out := make([]RoutePolicy, 0)
	for rows.Next() {
		var row RoutePolicy
		var attempts sql.NullInt64
		if err := rows.Scan(&row.ID, &row.Scope, &row.TenantID, &row.PublicModel, &attempts, &row.Sticky, &row.Cache, &row.Status, &row.CreatedAt, &row.UpdatedAt); err != nil {
			return nil, err
		}
		if attempts.Valid {
			n := int(attempts.Int64)
			row.FailoverAttempts = &n
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) GetRoutePolicy(id int64) (RoutePolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, IFNULL(tenant_id, 0), IFNULL(public_model, ''), failover_attempts,
		       IFNULL(sticky, ''), IFNULL(cache, ''), status, created_at, updated_at
		FROM gateway_route_policy WHERE id = ?`, id)
	if err != nil {
		return RoutePolicy{}, err
	}
	defer rows.Close()
	list, err := scanPolicies(rows)
	if err != nil {
		return RoutePolicy{}, err
	}
	if len(list) == 0 {
		return RoutePolicy{}, sql.ErrNoRows
	}
	return list[0], nil
}

func (s *Store) CreateRoutePolicy(row RoutePolicy) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO gateway_route_policy (scope, tenant_id, public_model, failover_attempts, sticky, cache, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		row.Scope, nullTenant(row.TenantID), nullString(row.PublicModel), nullAttempts(row.FailoverAttempts), nullString(row.Sticky), nullString(row.Cache), row.Status)
	if err != nil {
		if isDupErr(err) {
			return 0, errors.New("a policy for this scope already exists")
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateRoutePolicy(row RoutePolicy) error {
	res, err := s.DB.Exec(`
		UPDATE gateway_route_policy
		SET scope = ?, tenant_id = ?, public_model = ?, failover_attempts = ?, sticky = ?, cache = ?, status = ?
		WHERE id = ?`,
		row.Scope, nullTenant(row.TenantID), nullString(row.PublicModel), nullAttempts(row.FailoverAttempts), nullString(row.Sticky), nullString(row.Cache), row.Status, row.ID)
	if err != nil {
		if isDupErr(err) {
			return errors.New("a policy for this scope already exists")
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if _, err := s.GetRoutePolicy(row.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteRoutePolicy(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM gateway_route_policy WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func nullAttempts(n *int) any {
	if n == nil {
		return nil
	}
	return *n
}

func normalizePolicyStatus(s string) string {
	if strings.TrimSpace(s) == "disabled" {
		return "disabled"
	}
	return "enabled"
}
