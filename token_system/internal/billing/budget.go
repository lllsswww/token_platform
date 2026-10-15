package billing

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

const (
	budgetScopeTenant = "tenant"
	budgetScopeToken  = "token"
	budgetScopeMember = "member"
	budgetActionDeny  = "deny"
	budgetActionWarn  = "warn"
)

type budgetHit struct {
	ID     int64
	Scope  string
	Action string
	Limit  decimal.Decimal
	Spent  decimal.Decimal
}

// BudgetDecision is the pure deny/warn outcome for unit tests.
type BudgetDecision struct {
	Deny    bool
	Warn    bool
	Scope   string
	Limit   decimal.Decimal
	Spent   decimal.Decimal
	Est     decimal.Decimal
}

// EvaluateBudgets returns deny when any deny-action budget would exceed limit.
func EvaluateBudgets(hits []budgetHit, est decimal.Decimal) BudgetDecision {
	if est.IsNegative() {
		est = decimal.Zero
	}
	out := BudgetDecision{Est: est}
	for _, h := range hits {
		next := h.Spent.Add(est)
		if next.GreaterThan(h.Limit) {
			if h.Action == budgetActionDeny {
				out.Deny = true
				out.Scope = h.Scope
				out.Limit = h.Limit
				out.Spent = h.Spent
				return out
			}
			if h.Action == budgetActionWarn {
				out.Warn = true
				if out.Scope == "" {
					out.Scope = h.Scope
					out.Limit = h.Limit
					out.Spent = h.Spent
				}
			}
		}
	}
	return out
}

func periodKey(now time.Time) string {
	return now.UTC().Format("2006-01")
}

func (s *Service) CheckBudgets(ctx context.Context, tenantID, tokenID int64, costEst decimal.Decimal) error {
	if tenantID <= 0 || costEst.LessThanOrEqual(decimal.Zero) {
		return nil
	}
	hits, err := s.Store.LoadBudgetHits(ctx, tenantID, tokenID, s.now())
	if err != nil {
		return err
	}
	dec := EvaluateBudgets(hits, costEst)
	if dec.Warn {
		log.Printf("spend budget warn tenant=%d token=%d scope=%s spent=%s est=%s limit=%s",
			tenantID, tokenID, dec.Scope, dec.Spent.StringFixed(8), dec.Est.StringFixed(8), dec.Limit.StringFixed(8))
	}
	if dec.Deny {
		return fmt.Errorf("%w: scope=%s spent=%s est=%s limit=%s",
			ErrBudgetExceeded, dec.Scope, dec.Spent.StringFixed(8), dec.Est.StringFixed(8), dec.Limit.StringFixed(8))
	}
	return nil
}

func (s *Service) AddBudgetSpent(ctx context.Context, tenantID, tokenID int64, costReal decimal.Decimal) {
	if tenantID <= 0 || costReal.LessThanOrEqual(decimal.Zero) {
		return
	}
	if err := s.Store.AddBudgetSpent(ctx, tenantID, tokenID, costReal, s.now()); err != nil {
		log.Printf("add spend budget usage tenant=%d token=%d: %v", tenantID, tokenID, err)
	}
}

func (s *Store) LoadBudgetHits(ctx context.Context, tenantID, tokenID int64, now time.Time) ([]budgetHit, error) {
	memberID, err := s.tokenUserID(ctx, tokenID)
	if err != nil {
		return nil, err
	}
	key := periodKey(now)
	q := `
		SELECT b.id, b.scope, b.action, b.limit_amount, IFNULL(u.spent, 0)
		FROM spend_budget b
		LEFT JOIN spend_budget_usage u ON u.budget_id = b.id AND u.period_key = ?
		WHERE b.tenant_id = ? AND b.status = 'enabled' AND b.period = 'monthly' AND (`
	args := []any{key, tenantID}
	parts := []string{`(b.scope = ? AND b.scope_id = ?)`}
	args = append(args, budgetScopeTenant, tenantID)
	if tokenID > 0 {
		parts = append(parts, `(b.scope = ? AND b.scope_id = ?)`)
		args = append(args, budgetScopeToken, tokenID)
	}
	if memberID > 0 {
		parts = append(parts, `(b.scope = ? AND b.scope_id = ?)`)
		args = append(args, budgetScopeMember, memberID)
	}
	q += strings.Join(parts, " OR ") + `)`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]budgetHit, 0)
	for rows.Next() {
		var h budgetHit
		var limit, spent string
		if err := rows.Scan(&h.ID, &h.Scope, &h.Action, &limit, &spent); err != nil {
			return nil, err
		}
		h.Limit = dec(limit)
		h.Spent = dec(spent)
		h.Action = strings.ToLower(strings.TrimSpace(h.Action))
		if h.Action == "" {
			h.Action = budgetActionDeny
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) AddBudgetSpent(ctx context.Context, tenantID, tokenID int64, amount decimal.Decimal, now time.Time) error {
	hits, err := s.LoadBudgetHits(ctx, tenantID, tokenID, now)
	if err != nil {
		return err
	}
	if len(hits) == 0 {
		return nil
	}
	key := periodKey(now)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, h := range hits {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO spend_budget_usage (budget_id, period_key, spent)
			VALUES (?, ?, ?)
			ON DUPLICATE KEY UPDATE spent = spent + VALUES(spent)`,
			h.ID, key, amount.StringFixed(8)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) tokenUserID(ctx context.Context, tokenID int64) (int64, error) {
	if tokenID <= 0 {
		return 0, nil
	}
	var userID sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT user_id FROM token WHERE id = ?`, tokenID).Scan(&userID)
	if err != nil {
		if isNoRows(err) {
			return 0, nil
		}
		return 0, err
	}
	if userID.Valid {
		return userID.Int64, nil
	}
	return 0, nil
}
