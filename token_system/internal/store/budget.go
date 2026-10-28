package store

import (
	"database/sql"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const (
	BudgetScopeTenant = "tenant"
	BudgetScopeToken  = "token"
	BudgetScopeMember = "member"
	BudgetPeriodMonth = "monthly"
	BudgetActionDeny  = "deny"
	BudgetActionWarn  = "warn"
)

type SpendBudget struct {
	ID          int64           `json:"id"`
	TenantID    int64           `json:"tenant_id"`
	Scope       string          `json:"scope"`
	ScopeID     int64           `json:"scope_id"`
	ScopeName   string          `json:"scope_name,omitempty"`
	RoleCode    string          `json:"role_code,omitempty"`
	Period      string          `json:"period"`
	LimitAmount decimal.Decimal `json:"-"`
	LimitStr    string          `json:"limit_amount"`
	Action      string          `json:"action"`
	Status      string          `json:"status"`
	SpentStr    string          `json:"spent,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (s *Store) ListSpendBudgets() ([]SpendBudget, error) {
	rows, err := s.DB.Query(`
		SELECT p.id, p.tenant_id, p.scope, p.scope_id, p.period, p.limit_amount, p.action, p.status,
		       p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         WHEN p.scope = 'member' THEN IFNULL(NULLIF(u.display_name, ''), IFNULL(u.name, ''))
		         ELSE ''
		       END AS scope_name,
		       IFNULL(b.role_code, ''),
		       IFNULL(uage.spent, 0)
		FROM spend_budget p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		LEFT JOIN admin_user u ON p.scope = 'member' AND u.id = p.scope_id
		LEFT JOIN user_tenant_binding b ON p.scope = 'member' AND b.tenant_id = p.tenant_id AND b.user_id = p.scope_id
		LEFT JOIN spend_budget_usage uage ON uage.budget_id = p.id AND uage.period_key = DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m')
		ORDER BY FIELD(p.scope, 'tenant', 'token', 'member'), p.tenant_id, p.scope_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SpendBudget, 0)
	for rows.Next() {
		p, err := scanSpendBudget(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetSpendBudget(id int64) (SpendBudget, error) {
	return scanSpendBudget(s.DB.QueryRow(`
		SELECT p.id, p.tenant_id, p.scope, p.scope_id, p.period, p.limit_amount, p.action, p.status,
		       p.created_at, p.updated_at,
		       CASE
		         WHEN p.scope = 'tenant' THEN IFNULL(t.name, '')
		         WHEN p.scope = 'token' THEN IFNULL(CONCAT('sk-', k.token_prefix), '')
		         WHEN p.scope = 'member' THEN IFNULL(NULLIF(u.display_name, ''), IFNULL(u.name, ''))
		         ELSE ''
		       END AS scope_name,
		       IFNULL(b.role_code, ''),
		       IFNULL(uage.spent, 0)
		FROM spend_budget p
		LEFT JOIN tenant t ON p.scope = 'tenant' AND t.id = p.scope_id
		LEFT JOIN token k ON p.scope = 'token' AND k.id = p.scope_id
		LEFT JOIN admin_user u ON p.scope = 'member' AND u.id = p.scope_id
		LEFT JOIN user_tenant_binding b ON p.scope = 'member' AND b.tenant_id = p.tenant_id AND b.user_id = p.scope_id
		LEFT JOIN spend_budget_usage uage ON uage.budget_id = p.id AND uage.period_key = DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m')
		WHERE p.id = ?`, id), true)
}

func (s *Store) CreateSpendBudget(p SpendBudget) (int64, error) {
	res, err := s.DB.Exec(`
		INSERT INTO spend_budget (tenant_id, scope, scope_id, period, limit_amount, action, status)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.TenantID, p.Scope, p.ScopeID, p.Period, p.LimitAmount.StringFixed(8), p.Action, p.Status)
	if err != nil {
		if isDupErr(err) {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateSpendBudget(p SpendBudget) error {
	res, err := s.DB.Exec(`
		UPDATE spend_budget
		SET tenant_id = ?, scope = ?, scope_id = ?, period = ?, limit_amount = ?, action = ?, status = ?
		WHERE id = ?`,
		p.TenantID, p.Scope, p.ScopeID, p.Period, p.LimitAmount.StringFixed(8), p.Action, p.Status, p.ID)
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

func (s *Store) DeleteSpendBudget(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM spend_budget WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scanSpendBudget(sc scanner, withSpent bool) (SpendBudget, error) {
	var p SpendBudget
	var limit, spent, roleCode string
	var scopeName sql.NullString
	dest := []any{&p.ID, &p.TenantID, &p.Scope, &p.ScopeID, &p.Period, &limit, &p.Action, &p.Status, &p.CreatedAt, &p.UpdatedAt, &scopeName, &roleCode}
	if withSpent {
		dest = append(dest, &spent)
	}
	if err := sc.Scan(dest...); err != nil {
		return SpendBudget{}, err
	}
	p.LimitAmount = decimal.RequireFromString(strings.TrimSpace(limit))
	p.LimitStr = p.LimitAmount.StringFixed(8)
	if scopeName.Valid {
		p.ScopeName = scopeName.String
	}
	p.RoleCode = roleCode
	if withSpent {
		if strings.TrimSpace(spent) == "" {
			spent = "0"
		}
		p.SpentStr = decimal.RequireFromString(strings.TrimSpace(spent)).StringFixed(8)
	}
	return p, nil
}
