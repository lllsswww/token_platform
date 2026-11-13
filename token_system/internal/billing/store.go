package billing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type Store struct {
	DB *sql.DB
}

func NewStore(db *sql.DB) *Store {
	return &Store{DB: db}
}

func (s *Store) BackfillAccounts(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT IGNORE INTO accounts (tenant_id, currency, available_credit, frozen_credit, status, version)
		SELECT id, ?, 0, 0, ?, 0 FROM tenant`, DefaultCurrency, AccountActive)
	return err
}

func (s *Store) EnsureAccount(ctx context.Context, tenantID int64) (Account, error) {
	if tenantID <= 0 {
		return Account{}, fmt.Errorf("tenant_id is required")
	}
	cur := s.tenantCurrency(ctx, tenantID)
	_, err := s.DB.ExecContext(ctx, `
		INSERT IGNORE INTO accounts (tenant_id, currency, available_credit, frozen_credit, status, version)
		VALUES (?, ?, 0, 0, ?, 0)`, tenantID, cur, AccountActive)
	if err != nil {
		return Account{}, err
	}
	return s.GetAccountByTenant(ctx, tenantID)
}

func (s *Store) tenantCurrency(ctx context.Context, tenantID int64) string {
	var cur sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT settlement_currency FROM tenant WHERE id = ?`, tenantID).Scan(&cur)
	if err != nil || !cur.Valid || strings.TrimSpace(cur.String) == "" {
		return DefaultCurrency
	}
	return strings.ToUpper(strings.TrimSpace(cur.String))
}

func (s *Store) TenantBillingMode(ctx context.Context, tenantID int64) (string, error) {
	var mode sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT IFNULL(billing_mode, 'prepaid') FROM tenant WHERE id = ?`, tenantID).Scan(&mode)
	if err != nil {
		return "", err
	}
	return NormalizeBillingMode(mode.String), nil
}

func (s *Store) UpdateCreditLimit(ctx context.Context, accountID int64, limit decimal.Decimal) error {
	if limit.IsNegative() {
		return ErrInvalidAmount
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE accounts SET credit_limit = ?, version = version + 1 WHERE account_id = ?`,
		limit.StringFixed(8), accountID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("account not found")
	}
	return nil
}

func (s *Store) GetAccountByTenant(ctx context.Context, tenantID int64) (Account, error) {
	return scanAccount(s.DB.QueryRowContext(ctx, accountSelect+` WHERE a.tenant_id = ?`, tenantID))
}

func (s *Store) GetAccount(ctx context.Context, accountID int64) (Account, error) {
	return scanAccount(s.DB.QueryRowContext(ctx, accountSelect+` WHERE a.account_id = ?`, accountID))
}

func (s *Store) ListAccounts(ctx context.Context, tenantID int64) ([]Account, error) {
	q := accountSelect + ` WHERE 1=1`
	args := []any{}
	if tenantID > 0 {
		q += ` AND a.tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY a.account_id ASC`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Account, 0)
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetHoldByRequest(ctx context.Context, requestID string) (Hold, error) {
	return scanHold(s.DB.QueryRowContext(ctx, holdSelect+` WHERE h.request_id = ?`, requestID))
}

func (s *Store) GetHold(ctx context.Context, holdID string) (Hold, error) {
	return scanHold(s.DB.QueryRowContext(ctx, holdSelect+` WHERE h.hold_id = ?`, holdID))
}

func (s *Store) ListHolds(ctx context.Context, f ListFilter) ([]Hold, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "h.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.RequestID != "" {
		where = append(where, "h.request_id = ?")
		args = append(args, f.RequestID)
	}
	if f.Status != "" && !strings.EqualFold(f.Status, "all") {
		where = append(where, "h.status = ?")
		args = append(args, f.Status)
	} else if f.Status == "" {
		where = append(where, "h.status = ?")
		args = append(args, HoldActive)
	}
	if f.Model != "" {
		where = append(where, "h.model = ?")
		args = append(args, f.Model)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM holds h WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, holdSelect+` WHERE `+clause+` ORDER BY h.created_at DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Hold, 0)
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, h)
	}
	return out, total, rows.Err()
}

func (s *Store) ListExpiredActive(ctx context.Context, now time.Time, limit int) ([]Hold, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, holdSelect+`
		WHERE h.status = ? AND h.expire_at <= ?
		ORDER BY h.expire_at ASC LIMIT ?`, HoldActive, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Hold, 0)
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) ExtendHold(ctx context.Context, holdID string, expireAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE holds SET expire_at = ? WHERE hold_id = ? AND status = ?`, expireAt, holdID, HoldActive)
	return err
}

func (s *Store) ListSettleable(ctx context.Context, limit int) ([]Hold, error) {
	if limit < 1 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, holdSelect+`
		INNER JOIN usage_event e ON e.request_id = h.request_id
		WHERE h.status = ?
		ORDER BY h.created_at ASC
		LIMIT ?`, HoldActive, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Hold, 0)
	for rows.Next() {
		h, err := scanHold(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) UsageByRequest(ctx context.Context, requestID string) (prompt, completion int64, model string, err error) {
	fact, err := s.UsageFact(ctx, requestID)
	if err != nil {
		return 0, 0, "", err
	}
	return fact.PromptTokens, fact.CompletionTokens, fact.Model, nil
}

type UsageFact struct {
	RequestID        string
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	Model            string
	ChannelID        int64
	SKUCode          string
	ResourceID       string
	TenantID         int64
	Extra            []byte
	StatusCode       int
	UsageIncomplete  bool
	CreatedAt        time.Time
}

func (s *Store) UsageFact(ctx context.Context, requestID string) (UsageFact, error) {
	var f UsageFact
	var model, sku, resource sql.NullString
	var extra sql.NullString
	var incomplete int
	err := s.DB.QueryRowContext(ctx, `
		SELECT prompt_tokens, completion_tokens, total_tokens, model, IFNULL(channel_id, 0), IFNULL(sku_code, ''), IFNULL(resource_id, ''),
		       tenant_id, extra_usage, status_code, usage_incomplete, created_at
		FROM usage_event WHERE request_id = ?`, requestID).Scan(
		&f.PromptTokens, &f.CompletionTokens, &f.TotalTokens, &model, &f.ChannelID, &sku, &resource,
		&f.TenantID, &extra, &f.StatusCode, &incomplete, &f.CreatedAt)
	f.RequestID = requestID
	if err != nil {
		return UsageFact{}, err
	}
	if model.Valid {
		f.Model = model.String
	}
	if sku.Valid {
		f.SKUCode = sku.String
	}
	if resource.Valid {
		f.ResourceID = resource.String
	}
	if extra.Valid {
		f.Extra = []byte(extra.String)
	}
	f.UsageIncomplete = incomplete != 0
	return f, nil
}

type ChargeAgg struct {
	Model        string
	Amount       decimal.Decimal
	Tokens       int64
	RequestCount int64
}

func (s *Store) SumCharges(ctx context.Context, tenantID int64, start, end time.Time) (decimal.Decimal, int64, error) {
	var amount sql.NullString
	var tokens sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(amount), 0),
		       COALESCE((
		         SELECT SUM(tok) FROM (
		           SELECT MAX(input_tokens + output_tokens) AS tok
		           FROM ledger
		           WHERE tenant_id = ? AND type IN (?, ?, ?) AND status = ? AND created_at >= ? AND created_at < ?
		           GROUP BY request_id
		         ) per_request
		       ), 0)
		FROM ledger
		WHERE tenant_id = ? AND type IN (?, ?, ?) AND status = ? AND created_at >= ? AND created_at < ?`,
		tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end,
		tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end).Scan(&amount, &tokens)
	if err != nil {
		return zero, 0, err
	}
	sum := zero
	if amount.Valid {
		sum = dec(amount.String)
	}
	var tok int64
	if tokens.Valid {
		tok = tokens.Int64
	}
	return sum, tok, nil
}

func (s *Store) SumChargesByKind(ctx context.Context, tenantID int64, start, end time.Time) (token, compute, storage, network decimal.Decimal, tokens int64, err error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT kind, COALESCE(SUM(amount), 0), COALESCE(SUM(tok), 0)
		FROM (
			SELECT
				CASE
					WHEN request_id LIKE 'compute:%' THEN 'compute'
					WHEN request_id LIKE 'storage:%' THEN 'storage'
					WHEN request_id LIKE 'network:%' THEN 'network'
					ELSE 'token'
				END AS kind,
				request_id,
				SUM(amount) AS amount,
				MAX(input_tokens + output_tokens) AS tok
			FROM ledger
			WHERE tenant_id = ? AND type IN (?, ?, ?) AND status = ? AND created_at >= ? AND created_at < ?
			GROUP BY kind, request_id
		) per_request
		GROUP BY kind`, tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end)
	if err != nil {
		return zero, zero, zero, zero, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, amt string
		var tok sql.NullInt64
		if err := rows.Scan(&kind, &amt, &tok); err != nil {
			return zero, zero, zero, zero, 0, err
		}
		d := dec(amt)
		switch kind {
		case "compute":
			compute = compute.Add(d)
		case "storage":
			storage = storage.Add(d)
		case "network":
			network = network.Add(d)
		default:
			token = token.Add(d)
			if tok.Valid {
				tokens += tok.Int64
			}
		}
	}
	return token, compute, storage, network, tokens, rows.Err()
}

func (s *Store) SumChargesByModel(ctx context.Context, tenantID int64, start, end time.Time) ([]ChargeAgg, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT model, COALESCE(SUM(amount), 0), COALESCE(SUM(tok), 0), COALESCE(SUM(req), 0)
		FROM (
			SELECT IFNULL(NULLIF(IFNULL(h.model, e.model), ''), '(unknown)') AS model,
			       l.request_id,
			       SUM(l.amount) AS amount,
			       MAX(l.input_tokens + l.output_tokens) AS tok,
			       MAX(CASE WHEN l.request_id LIKE 'gap:%' THEN 0 ELSE 1 END) AS req
			FROM ledger l
			LEFT JOIN holds h ON h.request_id = l.request_id OR h.hold_id = l.hold_id
			LEFT JOIN usage_event e ON e.request_id = IF(l.request_id LIKE 'gap:%', SUBSTRING(l.request_id, 5), l.request_id)
			WHERE l.tenant_id = ? AND l.type IN (?, ?, ?) AND l.status = ? AND l.created_at >= ? AND l.created_at < ?
			GROUP BY model, l.request_id
		) per_request
		GROUP BY model
		ORDER BY SUM(amount) DESC`,
		tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ChargeAgg, 0)
	for rows.Next() {
		var a ChargeAgg
		var amt string
		if err := rows.Scan(&a.Model, &amt, &a.Tokens, &a.RequestCount); err != nil {
			return nil, err
		}
		a.Amount = dec(amt)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) SumUsage(ctx context.Context, tenantID int64, start, end time.Time) (tokens, requests int64, err error) {
	var tok, req sql.NullInt64
	err = s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(total_tokens), 0), COALESCE(SUM(request_count), 0)
		FROM usage_record
		WHERE tenant_id = ? AND period_start >= ? AND period_start < ?`,
		tenantID, start, end).Scan(&tok, &req)
	if err != nil {
		return 0, 0, err
	}
	if tok.Valid {
		tokens = tok.Int64
	}
	if req.Valid {
		requests = req.Int64
	}
	return tokens, requests, nil
}

// SumChargeableUsage totals LLM usage that settleFromUsage would Charge.
// Aligns with settle_policy: OK status charges even if incomplete when tokens exist;
// excludes resource metering request_ids (compute:/storage:/network:) which bill under separate kinds.
// Failed input_only charges are reflected on the ledger side only (policy is per-tenant).
func (s *Store) SumChargeableUsage(ctx context.Context, tenantID int64, start, end time.Time) (tokens, requests int64, err error) {
	var tok, req sql.NullInt64
	err = s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(total_tokens), 0), COUNT(*)
		FROM usage_event
		WHERE tenant_id = ? AND created_at >= ? AND created_at < ?
		  AND status_code >= 200 AND status_code < 400
		  AND (usage_incomplete = 0 OR (IFNULL(prompt_tokens,0) + IFNULL(completion_tokens,0)) > 0)
		  AND request_id NOT LIKE 'compute:%'
		  AND request_id NOT LIKE 'storage:%'
		  AND request_id NOT LIKE 'network:%'
		  AND request_id NOT LIKE 'gap:%'`,
		tenantID, start, end).Scan(&tok, &req)
	if err != nil {
		return 0, 0, err
	}
	if tok.Valid {
		tokens = tok.Int64
	}
	if req.Valid {
		requests = req.Int64
	}
	return tokens, requests, nil
}

// SumReconLedgerTokens sums tokens only from LLM product charges (excludes compute/storage/network/gap).
func (s *Store) SumReconLedgerTokens(ctx context.Context, tenantID int64, start, end time.Time) (int64, error) {
	var tokens sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE((
		  SELECT SUM(tok) FROM (
		    SELECT MAX(input_tokens + output_tokens) AS tok
		    FROM ledger
		    WHERE tenant_id = ? AND type IN (?, ?, ?) AND status = ?
		      AND created_at >= ? AND created_at < ?
		      AND request_id NOT LIKE 'compute:%'
		      AND request_id NOT LIKE 'storage:%'
		      AND request_id NOT LIKE 'network:%'
		      AND request_id NOT LIKE 'gap:%'
		    GROUP BY request_id
		  ) per_request
		), 0)`,
		tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end).Scan(&tokens)
	if err != nil {
		return 0, err
	}
	if tokens.Valid {
		return tokens.Int64, nil
	}
	return 0, nil
}

func (s *Store) ListTenantIDs(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM tenant ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) HasLedgerType(ctx context.Context, requestID, typ string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger WHERE request_id = ? AND type = ?`, requestID, typ).Scan(&n)
	return n > 0, err
}

func (s *Store) HasSettledCharge(ctx context.Context, requestID string) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM ledger
		WHERE request_id = ? AND type IN (?, ?, ?)`,
		requestID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge).Scan(&n)
	return n > 0, err
}

func (s *Store) ListLedger(ctx context.Context, f ListFilter) ([]Ledger, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.TenantID > 0 {
		where = append(where, "l.tenant_id = ?")
		args = append(args, f.TenantID)
	}
	if f.RequestID != "" {
		where = append(where, "l.request_id = ?")
		args = append(args, f.RequestID)
	}
	if f.Type != "" {
		where = append(where, "l.type = ?")
		args = append(args, f.Type)
	} else {
		// Default list hides occupancy bookkeeping; show settled money moves only.
		where = append(where, "l.type NOT IN (?, ?)")
		args = append(args, LedgerHold, LedgerRelease)
	}
	if !f.From.IsZero() {
		where = append(where, "l.created_at >= ?")
		args = append(args, f.From.UTC())
	}
	if !f.To.IsZero() {
		where = append(where, "l.created_at <= ?")
		args = append(args, f.To.UTC())
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM ledger l WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit, offset := f.LimitOffset()
	qargs := append(append([]any{}, args...), limit, offset)
	rows, err := s.DB.QueryContext(ctx, ledgerSelect+` WHERE `+clause+` ORDER BY l.id DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Ledger, 0)
	for rows.Next() {
		l, err := scanLedger(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	return out, total, rows.Err()
}

func (s *Store) ListAnomalies(ctx context.Context, f ListFilter) ([]Anomaly, error) {
	q := `SELECT id, request_id, hold_id, tenant_id, cost_est, cost_real, gap, status, created_at
		FROM billing_anomaly WHERE 1=1`
	args := []any{}
	if f.TenantID > 0 {
		q += ` AND tenant_id = ?`
		args = append(args, f.TenantID)
	}
	if f.Status != "" {
		q += ` AND status = ?`
		args = append(args, f.Status)
	}
	q += ` ORDER BY id DESC LIMIT 100`
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Anomaly, 0)
	for rows.Next() {
		var a Anomaly
		if err := rows.Scan(&a.ID, &a.RequestID, &a.HoldID, &a.TenantID, decimalScan(&a.CostEst), decimalScan(&a.CostReal), decimalScan(&a.Gap), &a.Status, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ListTopups(ctx context.Context, tenantID int64, limit int) ([]TestTopup, error) {
	if limit < 1 {
		limit = 20
	}
	q := `SELECT id, account_id, tenant_id, amount, currency, memo, created_at FROM billing_test_topup`
	args := []any{}
	if tenantID > 0 {
		q += ` WHERE tenant_id = ?`
		args = append(args, tenantID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]TestTopup, 0)
	for rows.Next() {
		var t TestTopup
		if err := rows.Scan(&t.ID, &t.AccountID, &t.TenantID, decimalScan(&t.Amount), &t.Currency, &t.Memo, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) EffectivePrice(ctx context.Context, model string, tenantID int64, at time.Time) (PricePlan, error) {
	model = strings.TrimSpace(model)
	if tenantID > 0 {
		p, err := s.latestScoped(ctx, "public_model", model, tenantID, at)
		if err == nil {
			return p, nil
		}
		if !isNoRows(err) {
			return PricePlan{}, err
		}
	}
	return s.latestList(ctx, "public_model", model, at)
}

func (s *Store) EffectivePriceBySKU(ctx context.Context, skuCode string, at time.Time) (PricePlan, error) {
	skuCode = strings.TrimSpace(skuCode)
	if skuCode == "" {
		return PricePlan{}, sql.ErrNoRows
	}
	return s.latestList(ctx, "sku_code", skuCode, at)
}

func (s *Store) latestList(ctx context.Context, col, value string, at time.Time) (PricePlan, error) {
	if col != "public_model" && col != "sku_code" {
		return PricePlan{}, fmt.Errorf("invalid price lookup column")
	}
	q := priceSelect + `
		WHERE ` + col + ` = ? AND status = ? AND tenant_id IS NULL
		  AND effective_from IS NOT NULL AND effective_from <= ?
		  AND (effective_to IS NULL OR effective_to > ?)
		ORDER BY effective_from DESC, version DESC
		LIMIT 1`
	return scanPrice(s.DB.QueryRowContext(ctx, q, value, PricePublished, at, at))
}

func (s *Store) latestScoped(ctx context.Context, col, value string, tenantID int64, at time.Time) (PricePlan, error) {
	if col != "public_model" && col != "sku_code" {
		return PricePlan{}, fmt.Errorf("invalid price lookup column")
	}
	q := priceSelect + `
		WHERE ` + col + ` = ? AND tenant_id = ? AND status = ?
		  AND effective_from IS NOT NULL AND effective_from <= ?
		  AND (effective_to IS NULL OR effective_to > ?)
		ORDER BY effective_from DESC, version DESC
		LIMIT 1`
	return scanPrice(s.DB.QueryRowContext(ctx, q, value, tenantID, PricePublished, at, at))
}

func (s *Store) latestPrice(ctx context.Context, col, value string, at time.Time) (PricePlan, error) {
	return s.latestList(ctx, col, value, at)
}

func (s *Store) ListPrices(ctx context.Context, model, status string) ([]PricePlan, error) {
	return s.ListPricesFiltered(ctx, PriceFilter{Model: model, Status: status})
}

// PriceFilter narrows ListPricesFiltered. Empty fields do not filter.
type PriceFilter struct {
	Model   string
	SKUCode string
	Status  string
}

// priceListQuery builds the SQL and args for a price_plan listing.
func priceListQuery(f PriceFilter) (string, []any) {
	q := priceSelect + ` WHERE 1=1`
	args := []any{}
	if f.Model != "" {
		q += ` AND public_model = ?`
		args = append(args, f.Model)
	}
	if f.SKUCode != "" {
		q += ` AND sku_code = ?`
		args = append(args, f.SKUCode)
	}
	if f.Status != "" {
		q += ` AND status = ?`
		args = append(args, f.Status)
	}
	q += ` ORDER BY public_model ASC, version DESC`
	return q, args
}

func (s *Store) ListPricesFiltered(ctx context.Context, f PriceFilter) ([]PricePlan, error) {
	q, args := priceListQuery(f)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PricePlan, 0)
	for rows.Next() {
		p, err := scanPrice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPrice(ctx context.Context, id int64) (PricePlan, error) {
	return scanPrice(s.DB.QueryRowContext(ctx, priceSelect+` WHERE id = ?`, id))
}

func (s *Store) NextPriceVersion(ctx context.Context, model string, tenantID int64) (int, error) {
	var n sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `
		SELECT MAX(version) FROM price_plan
		WHERE public_model = ? AND IFNULL(tenant_id, 0) = ?`, model, tenantID).Scan(&n)
	if err != nil {
		return 0, err
	}
	if !n.Valid {
		return 1, nil
	}
	return int(n.Int64) + 1, nil
}

func (s *Store) InsertDraft(ctx context.Context, p PricePlan) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO price_plan (public_model, sku_code, tenant_id, currency, input_price, output_price, unit_price, bill_unit, rules, version, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.PublicModel, nullIfEmpty(p.SKUCode), nullTenant(p.TenantID), p.Currency, p.InputPrice.StringFixed(8), p.OutputPrice.StringFixed(8),
		nullDecimal(p.HasUnit, p.UnitPrice), nullIfEmpty(p.BillUnit), nullJSON(p.Rules), p.Version, PriceDraft)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateDraft(ctx context.Context, p PricePlan) error {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE price_plan
		SET sku_code = ?, currency = ?, input_price = ?, output_price = ?, unit_price = ?, bill_unit = ?, rules = ?
		WHERE id = ? AND status = ?`,
		nullIfEmpty(p.SKUCode), p.Currency, p.InputPrice.StringFixed(8), p.OutputPrice.StringFixed(8),
		nullDecimal(p.HasUnit, p.UnitPrice), nullIfEmpty(p.BillUnit), nullJSON(p.Rules), p.ID, PriceDraft)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotDraft
	}
	return nil
}

func (s *Store) PublishPrice(ctx context.Context, id int64, at, to time.Time) error {
	var end any
	if !to.IsZero() {
		end = to
	}
	res, err := s.DB.ExecContext(ctx, `
		UPDATE price_plan SET status = ?, effective_from = ?, effective_to = ?
		WHERE id = ? AND status = ?`, PricePublished, at, end, id, PriceDraft)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrAlreadyPublished
	}
	return nil
}

func (s *Store) DeleteDraft(ctx context.Context, id int64) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM price_plan WHERE id = ? AND status = ?`, id, PriceDraft)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotDraft
	}
	return nil
}

func (s *Store) SetPriceStatus(ctx context.Context, id int64, from, to string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE price_plan SET status = ? WHERE id = ? AND status = ?`, to, id, from)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		if to == PriceRetired {
			return ErrNotPublished
		}
		return ErrNotRetired
	}
	return nil
}

const accountSelect = `
	SELECT a.account_id, a.tenant_id, IFNULL(t.name, ''), a.currency,
	       a.available_credit, a.frozen_credit, a.credit_limit, a.status, a.version,
	       a.created_at, a.updated_at, IFNULL(t.billing_mode, 'prepaid')
	FROM accounts a
	LEFT JOIN tenant t ON t.id = a.tenant_id`

const holdSelect = `
	SELECT h.hold_id, h.account_id, h.tenant_id, IFNULL(h.token_id, 0), h.request_id, IFNULL(h.model, ''),
	       IFNULL(h.price_plan_id, 0), IFNULL(h.exchange_rate_id, 0),
	       h.cost_est, IFNULL(h.gift_reserved, 0), h.cost_real, h.status, h.expire_at, h.created_at
	FROM holds h`

const ledgerSelect = `
	SELECT l.id, l.account_id, l.tenant_id, IFNULL(l.request_id, ''), IFNULL(l.hold_id, ''),
	       l.type, l.amount, l.currency, l.input_tokens, l.output_tokens,
	       IFNULL(l.price_version, 0), IFNULL(l.price_plan_id, 0), l.rating_detail, l.status, l.created_at
	FROM ledger l`

const priceSelect = `
	SELECT id, public_model, IFNULL(sku_code, ''), currency, input_price, output_price, unit_price,
	       version, status, effective_from, created_at, updated_at, IFNULL(tenant_id, 0), rules, IFNULL(bill_unit, ''),
	       effective_to
	FROM price_plan`

type scanner interface {
	Scan(dest ...any) error
}

func scanAccount(sc scanner) (Account, error) {
	var a Account
	var limit sql.NullString
	var mode sql.NullString
	err := sc.Scan(
		&a.AccountID, &a.TenantID, &a.TenantName, &a.Currency,
		decimalScan(&a.AvailableCredit), decimalScan(&a.FrozenCredit), &limit,
		&a.Status, &a.Version, &a.CreatedAt, &a.UpdatedAt, &mode,
	)
	if err != nil {
		return Account{}, err
	}
	if limit.Valid && strings.TrimSpace(limit.String) != "" {
		a.CreditLimit = dec(limit.String)
		a.HasCreditLimit = true
	}
	a.BillingMode = NormalizeBillingMode(mode.String)
	return a, nil
}

func scanHold(sc scanner) (Hold, error) {
	var h Hold
	var real sql.NullString
	err := sc.Scan(&h.HoldID, &h.AccountID, &h.TenantID, &h.TokenID, &h.RequestID, &h.Model,
		&h.PricePlanID, &h.ExchangeRateID,
		decimalScan(&h.CostEst), decimalScan(&h.GiftReserved), &real, &h.Status, &h.ExpireAt, &h.CreatedAt)
	if err != nil {
		return Hold{}, err
	}
	if real.Valid && strings.TrimSpace(real.String) != "" {
		h.CostReal = dec(real.String)
		h.HasReal = true
	}
	return h, nil
}

func scanLedger(sc scanner) (Ledger, error) {
	var l Ledger
	var detail sql.NullString
	err := sc.Scan(&l.ID, &l.AccountID, &l.TenantID, &l.RequestID, &l.HoldID,
		&l.Type, decimalScan(&l.Amount), &l.Currency, &l.InputTokens, &l.OutputTokens,
		&l.PriceVersion, &l.PricePlanID, &detail, &l.Status, &l.CreatedAt)
	if err != nil {
		return Ledger{}, err
	}
	if detail.Valid && strings.TrimSpace(detail.String) != "" && detail.String != "null" {
		l.RatingDetail = json.RawMessage(detail.String)
	}
	return l, nil
}

func scanPrice(sc scanner) (PricePlan, error) {
	var p PricePlan
	var unit sql.NullString
	var eff, to sql.NullTime
	var rules sql.NullString
	err := sc.Scan(&p.ID, &p.PublicModel, &p.SKUCode, &p.Currency,
		decimalScan(&p.InputPrice), decimalScan(&p.OutputPrice), &unit,
		&p.Version, &p.Status, &eff, &p.CreatedAt, &p.UpdatedAt, &p.TenantID, &rules, &p.BillUnit, &to)
	if err != nil {
		return PricePlan{}, err
	}
	if to.Valid {
		p.EffectiveTo = to.Time
		p.HasEffectiveTo = true
	}
	if unit.Valid && strings.TrimSpace(unit.String) != "" {
		p.UnitPrice = dec(unit.String)
		p.HasUnit = true
	}
	if eff.Valid {
		p.EffectiveFrom = eff.Time
		p.HasEffective = true
	}
	if rules.Valid && strings.TrimSpace(rules.String) != "" && rules.String != "null" {
		p.Rules = json.RawMessage(rules.String)
	}
	return p, nil
}

type decDest struct{ d *decimal.Decimal }

func decimalScan(d *decimal.Decimal) sql.Scanner {
	return decDest{d: d}
}

func (d decDest) Scan(src any) error {
	if d.d == nil {
		return nil
	}
	switch v := src.(type) {
	case nil:
		*d.d = zero
		return nil
	case []byte:
		*d.d = dec(string(v))
		return nil
	case string:
		*d.d = dec(v)
		return nil
	default:
		return fmt.Errorf("cannot scan %T into decimal", src)
	}
}

func nullIfEmpty(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}

func nullDecimal(ok bool, d decimal.Decimal) any {
	if !ok {
		return nil
	}
	return d.StringFixed(8)
}

func nullTenant(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullJSON(raw json.RawMessage) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	return trimmed
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func (s *Store) FailChargePolicy(ctx context.Context, tenantID int64) (string, error) {
	var policy string
	err := s.DB.QueryRowContext(ctx, `
		SELECT IFNULL(fail_charge_policy, 'waive') FROM tenant WHERE id = ?`, tenantID).Scan(&policy)
	if err != nil {
		return FailChargeWaive, err
	}
	return NormalizeFailChargePolicy(policy), nil
}

func (s *Store) RouteCostPrices(ctx context.Context, tenantID, channelID int64, model string) (input, output decimal.Decimal, ok bool, err error) {
	model = strings.TrimSpace(model)
	if channelID <= 0 || model == "" {
		return zero, zero, false, nil
	}
	var inRaw, outRaw sql.NullString
	err = s.DB.QueryRowContext(ctx, `
		SELECT cost_input_price, cost_output_price
		FROM model_route
		WHERE public_model = ? AND channel_id = ? AND (tenant_id = ? OR tenant_id IS NULL)
		  AND (cost_input_price IS NOT NULL OR cost_output_price IS NOT NULL)
		ORDER BY CASE WHEN tenant_id = ? THEN 0 ELSE 1 END, id ASC
		LIMIT 1`, model, channelID, tenantID, tenantID).Scan(&inRaw, &outRaw)
	if err != nil {
		if isNoRows(err) {
			return zero, zero, false, nil
		}
		return zero, zero, false, err
	}
	if inRaw.Valid {
		input = dec(inRaw.String)
		ok = true
	}
	if outRaw.Valid {
		output = dec(outRaw.String)
		ok = true
	}
	return input, output, ok, nil
}

func (s *Store) RouteUnitCost(ctx context.Context, tenantID, channelID int64, model string) (decimal.Decimal, bool, error) {
	model = strings.TrimSpace(model)
	if channelID <= 0 || model == "" {
		return zero, false, nil
	}
	var raw sql.NullString
	err := s.DB.QueryRowContext(ctx, `
		SELECT cost_unit_price
		FROM model_route
		WHERE public_model = ? AND channel_id = ? AND (tenant_id = ? OR tenant_id IS NULL)
		  AND cost_unit_price IS NOT NULL
		ORDER BY CASE WHEN tenant_id = ? THEN 0 ELSE 1 END, id ASC
		LIMIT 1`, model, channelID, tenantID, tenantID).Scan(&raw)
	if err != nil {
		if isNoRows(err) {
			return zero, false, nil
		}
		return zero, false, err
	}
	if !raw.Valid {
		return zero, false, nil
	}
	return dec(raw.String), true, nil
}

type UpstreamCostRow struct {
	RequestID  string
	TenantID   int64
	ChannelID  int64
	Model      string
	InputTok   int64
	OutputTok  int64
	Amount     decimal.Decimal
	Currency   string
	OccurredAt time.Time
}

func (s *Store) InsertUpstreamCost(ctx context.Context, row UpstreamCostRow) error {
	if strings.TrimSpace(row.RequestID) == "" || row.Amount.LessThanOrEqual(zero) {
		return nil
	}
	cur := strings.ToUpper(strings.TrimSpace(row.Currency))
	if cur == "" {
		cur = DefaultCurrency
	}
	at := row.OccurredAt
	if at.IsZero() {
		at = time.Now()
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT IGNORE INTO upstream_cost (
			request_id, tenant_id, channel_id, model, input_tokens, output_tokens, amount, currency, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		row.RequestID, row.TenantID, row.ChannelID, row.Model, row.InputTok, row.OutputTok,
		row.Amount.StringFixed(8), cur, at)
	return err
}

type UpstreamCostSum struct {
	ChannelID int64
	Amount    decimal.Decimal
	Currency  string
}

func (s *Store) SumUpstreamCostByChannel(ctx context.Context, start, end time.Time) ([]UpstreamCostSum, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT channel_id, COALESCE(SUM(amount), 0), MAX(currency)
		FROM upstream_cost
		WHERE created_at >= ? AND created_at < ?
		GROUP BY channel_id`, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UpstreamCostSum, 0)
	for rows.Next() {
		var row UpstreamCostSum
		var amt string
		var cur sql.NullString
		if err := rows.Scan(&row.ChannelID, &amt, &cur); err != nil {
			return nil, err
		}
		row.Amount = dec(amt)
		if cur.Valid {
			row.Currency = cur.String
		}
		if row.Currency == "" {
			row.Currency = DefaultCurrency
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Store) RatingProfile(ctx context.Context, tenantID int64) (RatingProfile, error) {
	var p RatingProfile
	err := s.DB.QueryRowContext(ctx, `
		SELECT IFNULL(billing_cycle, 'monthly'), IFNULL(settlement_currency, 'CNY'), IFNULL(timezone, 'Asia/Shanghai')
		FROM tenant WHERE id = ?`, tenantID).Scan(&p.BillingCycle, &p.SettlementCurrency, &p.Timezone)
	if err != nil {
		return RatingProfile{}, err
	}
	p.SettlementCurrency = strings.ToUpper(strings.TrimSpace(p.SettlementCurrency))
	if p.SettlementCurrency == "" {
		p.SettlementCurrency = DefaultCurrency
	}
	p.Timezone = strings.TrimSpace(p.Timezone)
	if p.Timezone == "" {
		p.Timezone = defaultTimezone
	}
	return p, nil
}

func (s *Store) TenantExists(ctx context.Context, tenantID int64) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tenant WHERE id = ?`, tenantID).Scan(&n)
	return n > 0, err
}

func (s *Store) LockSettled(ctx context.Context, tx *sql.Tx, tenantID int64, model string, start, end time.Time) (int64, error) {
	if _, err := tx.ExecContext(ctx, `
		INSERT IGNORE INTO rating_accumulator (tenant_id, public_model, period_start, period_end, settled_tokens, version)
		VALUES (?, ?, ?, ?, 0, 0)`, tenantID, model, start, end); err != nil {
		return 0, err
	}
	var n int64
	err := tx.QueryRowContext(ctx, `
		SELECT settled_tokens FROM rating_accumulator
		WHERE tenant_id = ? AND public_model = ? AND period_start = ?
		FOR UPDATE`, tenantID, model, start).Scan(&n)
	return n, err
}

func (s *Store) ReadSettled(ctx context.Context, tenantID int64, model string, start time.Time) (int64, error) {
	var n sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `
		SELECT settled_tokens FROM rating_accumulator
		WHERE tenant_id = ? AND public_model = ? AND period_start = ?`, tenantID, model, start).Scan(&n)
	if err != nil {
		if isNoRows(err) {
			return 0, nil
		}
		return 0, err
	}
	if !n.Valid {
		return 0, nil
	}
	return n.Int64, nil
}

func (s *Store) AddSettled(ctx context.Context, tx *sql.Tx, tenantID int64, model string, start time.Time, delta int64) error {
	if delta <= 0 {
		return nil
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE rating_accumulator
		SET settled_tokens = settled_tokens + ?, version = version + 1
		WHERE tenant_id = ? AND public_model = ? AND period_start = ?`,
		delta, tenantID, model, start)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("rating accumulator missing")
	}
	return nil
}

func (s *Store) LatestRate(ctx context.Context, from, to string, at time.Time) (ExchangeRate, error) {
	return scanRate(s.DB.QueryRowContext(ctx, `
		SELECT id, from_ccy, to_ccy, rate, effective_from, source, status, created_at
		FROM exchange_rate
		WHERE from_ccy = ? AND to_ccy = ? AND status = ? AND effective_from <= ?
		ORDER BY effective_from DESC, id DESC
		LIMIT 1`, from, to, PricePublished, at))
}

func (s *Store) GetRate(ctx context.Context, id int64) (ExchangeRate, error) {
	return scanRate(s.DB.QueryRowContext(ctx, `
		SELECT id, from_ccy, to_ccy, rate, effective_from, source, status, created_at
		FROM exchange_rate WHERE id = ?`, id))
}

func (s *Store) ListRates(ctx context.Context) ([]ExchangeRate, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, from_ccy, to_ccy, rate, effective_from, source, status, created_at
		FROM exchange_rate ORDER BY effective_from DESC, id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ExchangeRate, 0)
	for rows.Next() {
		r, err := scanRate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) InsertRate(ctx context.Context, r ExchangeRate) (int64, error) {
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO exchange_rate (from_ccy, to_ccy, rate, effective_from, source, status)
		VALUES (?, ?, ?, ?, ?, ?)`,
		r.FromCCY, r.ToCCY, r.Rate.StringFixed(8), r.EffectiveFrom, r.Source, PricePublished)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListRatingDetails(ctx context.Context, tenantID int64, start, end time.Time) ([]json.RawMessage, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT MIN(rating_detail)
		FROM ledger
		WHERE tenant_id = ? AND type IN (?, ?, ?) AND status = ?
		  AND created_at >= ? AND created_at < ?
		  AND rating_detail IS NOT NULL
		GROUP BY request_id
		ORDER BY MIN(id) ASC`,
		tenantID, LedgerCharge, LedgerGiftCharge, LedgerBundleCharge, LedgerConfirmed, start, end)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]json.RawMessage, 0)
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if raw.Valid && strings.TrimSpace(raw.String) != "" && raw.String != "null" {
			out = append(out, json.RawMessage(raw.String))
		}
	}
	return out, rows.Err()
}

func (s *Store) PublishedCandidates(ctx context.Context, tenantID int64, at time.Time) ([]PricePlan, error) {
	q := priceSelect + `
		WHERE status = ? AND effective_from IS NOT NULL AND effective_from <= ?
		  AND (tenant_id IS NULL OR tenant_id = ?)`
	rows, err := s.DB.QueryContext(ctx, q, PricePublished, at, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PricePlan, 0)
	for rows.Next() {
		p, err := scanPrice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanRate(sc scanner) (ExchangeRate, error) {
	var r ExchangeRate
	err := sc.Scan(&r.ID, &r.FromCCY, &r.ToCCY, decimalScan(&r.Rate), &r.EffectiveFrom, &r.Source, &r.Status, &r.CreatedAt)
	return r, err
}

func isDup(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate") || strings.Contains(msg, "unique")
}

func isNoRows(err error) bool {
	return errors.Is(err, sql.ErrNoRows)
}
