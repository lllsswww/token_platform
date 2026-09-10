package store

import (
	"database/sql"
	"time"
)

type RateLimitPolicy struct {
	ID        int64     `json:"id"`
	Scope     string    `json:"scope"`
	ScopeID   int64     `json:"scope_id"`
	ScopeName string    `json:"scope_name,omitempty"`
	Metric    string    `json:"metric"`
	Threshold int64     `json:"threshold"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type QuotaPolicy struct {
	ID         int64     `json:"id"`
	Scope      string    `json:"scope"`
	ScopeID    int64     `json:"scope_id"`
	ScopeName  string    `json:"scope_name,omitempty"`
	Period     string    `json:"period"`
	LimitValue int64     `json:"limit_value"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func (s *Store) ListRateLimits() ([]RateLimitPolicy, error) {
	rows, err := s.DB.Query(`
		SELECT p.id, p.scope, p.scope_id, p.metric, p.threshold, p.status, p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'global' THEN '全平台'
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         ELSE ''
		       END AS scope_name
		FROM rate_limit_policy p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		ORDER BY FIELD(p.scope, 'global', 'tenant', 'token'), p.scope_id, p.metric`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RateLimitPolicy, 0)
	for rows.Next() {
		var p RateLimitPolicy
		if err := rows.Scan(&p.ID, &p.Scope, &p.ScopeID, &p.Metric, &p.Threshold, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.ScopeName); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetRateLimit(id int64) (RateLimitPolicy, error) {
	var p RateLimitPolicy
	err := s.DB.QueryRow(`
		SELECT p.id, p.scope, p.scope_id, p.metric, p.threshold, p.status, p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'global' THEN '全平台'
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         ELSE ''
		       END AS scope_name
		FROM rate_limit_policy p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		WHERE p.id = ?`, id).Scan(
		&p.ID, &p.Scope, &p.ScopeID, &p.Metric, &p.Threshold, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.ScopeName)
	return p, err
}

func (s *Store) CreateRateLimit(p RateLimitPolicy) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO rate_limit_policy (scope, scope_id, metric, threshold, status)
		VALUES (?, ?, ?, ?, ?)`, p.Scope, p.ScopeID, p.Metric, p.Threshold, p.Status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateRateLimit(p RateLimitPolicy) error {
	res, err := s.DB.Exec(`
		UPDATE rate_limit_policy
		SET scope = ?, scope_id = ?, metric = ?, threshold = ?, status = ?
		WHERE id = ?`, p.Scope, p.ScopeID, p.Metric, p.Threshold, p.Status, p.ID)
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteRateLimit(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM rate_limit_policy WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListQuotas() ([]QuotaPolicy, error) {
	rows, err := s.DB.Query(`
		SELECT p.id, p.scope, p.scope_id, p.period, p.limit_value, p.status, p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         ELSE ''
		       END AS scope_name
		FROM quota_policy p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		ORDER BY FIELD(p.scope, 'tenant', 'token'), p.scope_id, p.period`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QuotaPolicy, 0)
	for rows.Next() {
		var p QuotaPolicy
		if err := rows.Scan(&p.ID, &p.Scope, &p.ScopeID, &p.Period, &p.LimitValue, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.ScopeName); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetQuota(id int64) (QuotaPolicy, error) {
	var p QuotaPolicy
	err := s.DB.QueryRow(`
		SELECT p.id, p.scope, p.scope_id, p.period, p.limit_value, p.status, p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         ELSE ''
		       END AS scope_name
		FROM quota_policy p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		WHERE p.id = ?`, id).Scan(
		&p.ID, &p.Scope, &p.ScopeID, &p.Period, &p.LimitValue, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.ScopeName)
	return p, err
}

func (s *Store) CreateQuota(p QuotaPolicy) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO quota_policy (scope, scope_id, period, limit_value, status)
		VALUES (?, ?, ?, ?, ?)`, p.Scope, p.ScopeID, p.Period, p.LimitValue, p.Status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateQuota(p QuotaPolicy) error {
	res, err := s.DB.Exec(`
		UPDATE quota_policy
		SET scope = ?, scope_id = ?, period = ?, limit_value = ?, status = ?
		WHERE id = ?`, p.Scope, p.ScopeID, p.Period, p.LimitValue, p.Status, p.ID)
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteQuota(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM quota_policy WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListEnabledRateLimits() ([]RateLimitPolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, scope_id, metric, threshold, status, created_at, updated_at
		FROM rate_limit_policy WHERE status = 'enabled' AND threshold > 0
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RateLimitPolicy, 0)
	for rows.Next() {
		var p RateLimitPolicy
		if err := rows.Scan(&p.ID, &p.Scope, &p.ScopeID, &p.Metric, &p.Threshold, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ListEnabledQuotas() ([]QuotaPolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, scope_id, period, limit_value, status, created_at, updated_at
		FROM quota_policy WHERE status = 'enabled' AND limit_value > 0
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]QuotaPolicy, 0)
	for rows.Next() {
		var p QuotaPolicy
		if err := rows.Scan(&p.ID, &p.Scope, &p.ScopeID, &p.Period, &p.LimitValue, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
