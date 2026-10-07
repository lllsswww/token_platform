package store

import (
	"database/sql"
	"time"
)

type RateLimitPolicy struct {
	ID          int64     `json:"id"`
	Scope       string    `json:"scope"`
	ScopeID     int64     `json:"scope_id"`
	ScopeName   string    `json:"scope_name,omitempty"`
	Metric      string    `json:"metric"`
	Threshold   int64     `json:"threshold"`
	PublicModel string    `json:"public_model,omitempty"`
	Algo        string    `json:"algo"`
	Action      string    `json:"action"`
	DegradeTo   string    `json:"degrade_to,omitempty"`
	Window      int       `json:"window"`
	MaxWaitMs   int       `json:"max_wait_ms"`
	Priority    int       `json:"priority"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const rateLimitListSelect = `
		SELECT p.id, p.scope, p.scope_id, p.metric, p.threshold, p.status, p.created_at, p.updated_at,
		       IFNULL(p.public_model, ''), IFNULL(p.algo, 'fixed'), IFNULL(p.action, 'deny'), IFNULL(p.degrade_to, ''),
		       IFNULL(p.window_sec, 0), IFNULL(p.max_wait_ms, 0), IFNULL(p.priority, 0),
		       CASE
		         WHEN p.scope = 'global' THEN '全平台'
		         WHEN p.scope = 'api' THEN IFNULL(p.public_model, '')
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'tenant_model' THEN TRIM(CONCAT(IFNULL(t.name, ''), ' · ', IFNULL(p.public_model, '')))
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         WHEN p.scope = 'token_model' THEN TRIM(CONCAT(IFNULL(CONCAT('sk-', k.token_prefix), ''), ' · ', IFNULL(p.public_model, '')))
		         WHEN p.scope = 'user' THEN IFNULL(NULLIF(u.email, ''), IFNULL(u.name, ''))
		         ELSE ''
		       END AS scope_name
		FROM rate_limit_policy p
		LEFT JOIN tenant t ON p.scope IN ('tenant', 'tenant_model') AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope IN ('token', 'token_model') AND k.id = p.scope_id
		LEFT JOIN admin_user u ON p.scope = 'user' AND u.id = p.scope_id`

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
	rows, err := s.DB.Query(rateLimitListSelect + `
		ORDER BY FIELD(p.scope, 'global', 'api', 'tenant', 'tenant_model', 'user', 'token', 'token_model'), p.scope_id, p.public_model, p.metric`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RateLimitPolicy, 0)
	for rows.Next() {
		p, err := scanRateLimit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetRateLimit(id int64) (RateLimitPolicy, error) {
	return scanRateLimit(s.DB.QueryRow(rateLimitListSelect+` WHERE p.id = ?`, id))
}

func (s *Store) CreateRateLimit(p RateLimitPolicy) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO rate_limit_policy (
			scope, scope_id, metric, threshold, public_model, algo, action, degrade_to,
			window_sec, max_wait_ms, priority, status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Scope, p.ScopeID, p.Metric, p.Threshold, p.PublicModel, p.Algo, p.Action, nullString(p.DegradeTo),
		p.Window, p.MaxWaitMs, p.Priority, p.Status)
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
		SET scope = ?, scope_id = ?, metric = ?, threshold = ?, public_model = ?, algo = ?, action = ?,
		    degrade_to = ?, window_sec = ?, max_wait_ms = ?, priority = ?, status = ?
		WHERE id = ?`,
		p.Scope, p.ScopeID, p.Metric, p.Threshold, p.PublicModel, p.Algo, p.Action, nullString(p.DegradeTo),
		p.Window, p.MaxWaitMs, p.Priority, p.Status, p.ID)
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM rate_limit_policy WHERE id = ?`, p.ID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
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
		SELECT id, scope, scope_id, metric, threshold, status, created_at, updated_at,
		       IFNULL(public_model, ''), IFNULL(algo, 'fixed'), IFNULL(action, 'deny'), IFNULL(degrade_to, ''),
		       IFNULL(window_sec, 0), IFNULL(max_wait_ms, 0), IFNULL(priority, 0), ''
		FROM rate_limit_policy WHERE status = 'enabled' AND threshold > 0
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RateLimitPolicy, 0)
	for rows.Next() {
		p, err := scanRateLimit(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanRateLimit(sc scanner) (RateLimitPolicy, error) {
	var p RateLimitPolicy
	err := sc.Scan(
		&p.ID, &p.Scope, &p.ScopeID, &p.Metric, &p.Threshold, &p.Status, &p.CreatedAt, &p.UpdatedAt,
		&p.PublicModel, &p.Algo, &p.Action, &p.DegradeTo, &p.Window, &p.MaxWaitMs, &p.Priority, &p.ScopeName,
	)
	return p, err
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

type ValidatePolicy struct {
	ID              int64     `json:"id"`
	Scope           string    `json:"scope"`
	ScopeID         int64     `json:"scope_id"`
	ScopeName       string    `json:"scope_name,omitempty"`
	MaxTokensLimit  *int64    `json:"max_tokens_limit,omitempty"`
	TemperatureMin  *float64  `json:"temperature_min,omitempty"`
	TemperatureMax  *float64  `json:"temperature_max,omitempty"`
	TopPMin         *float64  `json:"top_p_min,omitempty"`
	TopPMax         *float64  `json:"top_p_max,omitempty"`
	AllowSSE        bool      `json:"allow_sse"`
	AllowTools      bool      `json:"allow_tools"`
	AllowMultimodal bool      `json:"allow_multimodal"`
	Status          string    `json:"status"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

const validatePolicySelect = `
		SELECT p.id, p.scope, p.scope_id, p.max_tokens_limit, p.temperature_min, p.temperature_max,
		       p.top_p_min, p.top_p_max, p.allow_sse, p.allow_tools, p.allow_multimodal,
		       p.status, p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'global' THEN '全平台'
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         ELSE ''
		       END AS scope_name
		FROM request_validate_policy p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id`

func (s *Store) ListValidatePolicies() ([]ValidatePolicy, error) {
	rows, err := s.DB.Query(validatePolicySelect + ` ORDER BY FIELD(p.scope, 'global', 'tenant', 'token'), p.scope_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ValidatePolicy, 0)
	for rows.Next() {
		p, err := scanValidatePolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetValidatePolicy(id int64) (ValidatePolicy, error) {
	return scanValidatePolicy(s.DB.QueryRow(validatePolicySelect+` WHERE p.id = ?`, id))
}

func (s *Store) CreateValidatePolicy(p ValidatePolicy) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO request_validate_policy (
			scope, scope_id, max_tokens_limit, temperature_min, temperature_max, top_p_min, top_p_max,
			allow_sse, allow_tools, allow_multimodal, status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Scope, p.ScopeID, nullInt64Ptr(p.MaxTokensLimit), nullFloat(p.TemperatureMin), nullFloat(p.TemperatureMax),
		nullFloat(p.TopPMin), nullFloat(p.TopPMax), boolInt(p.AllowSSE), boolInt(p.AllowTools), boolInt(p.AllowMultimodal), p.Status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateValidatePolicy(p ValidatePolicy) error {
	res, err := s.DB.Exec(`
		UPDATE request_validate_policy
		SET scope = ?, scope_id = ?, max_tokens_limit = ?, temperature_min = ?, temperature_max = ?,
		    top_p_min = ?, top_p_max = ?, allow_sse = ?, allow_tools = ?, allow_multimodal = ?, status = ?
		WHERE id = ?`,
		p.Scope, p.ScopeID, nullInt64Ptr(p.MaxTokensLimit), nullFloat(p.TemperatureMin), nullFloat(p.TemperatureMax),
		nullFloat(p.TopPMin), nullFloat(p.TopPMax), boolInt(p.AllowSSE), boolInt(p.AllowTools), boolInt(p.AllowMultimodal), p.Status, p.ID)
	if err != nil {
		if isDupErr(err) {
			return ErrDuplicate
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		var exists int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM request_validate_policy WHERE id = ?`, p.ID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

func (s *Store) DeleteValidatePolicy(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM request_validate_policy WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListEnabledValidatePolicies() ([]ValidatePolicy, error) {
	rows, err := s.DB.Query(`
		SELECT id, scope, scope_id, max_tokens_limit, temperature_min, temperature_max,
		       top_p_min, top_p_max, allow_sse, allow_tools, allow_multimodal,
		       status, created_at, updated_at, ''
		FROM request_validate_policy WHERE status = 'enabled'
		ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ValidatePolicy, 0)
	for rows.Next() {
		p, err := scanValidatePolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanValidatePolicy(sc scanner) (ValidatePolicy, error) {
	var p ValidatePolicy
	var maxTok sql.NullInt64
	var tMin, tMax, pMin, pMax sql.NullFloat64
	var sse, tools, multi int
	err := sc.Scan(
		&p.ID, &p.Scope, &p.ScopeID, &maxTok, &tMin, &tMax, &pMin, &pMax,
		&sse, &tools, &multi, &p.Status, &p.CreatedAt, &p.UpdatedAt, &p.ScopeName,
	)
	if err != nil {
		return ValidatePolicy{}, err
	}
	if maxTok.Valid {
		v := maxTok.Int64
		p.MaxTokensLimit = &v
	}
	p.TemperatureMin = floatPtr(tMin)
	p.TemperatureMax = floatPtr(tMax)
	p.TopPMin = floatPtr(pMin)
	p.TopPMax = floatPtr(pMax)
	p.AllowSSE = sse != 0
	p.AllowTools = tools != 0
	p.AllowMultimodal = multi != 0
	return p, nil
}

func floatPtr(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	v := n.Float64
	return &v
}

func nullInt64Ptr(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullFloat(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}
