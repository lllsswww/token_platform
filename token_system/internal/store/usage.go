package store

import (
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"token_system/internal/usage"
)

type UsageRow struct {
	RequestID        string
	TenantID         int64
	TenantName       string
	TokenID          int64
	TokenPrefix      string
	Model            string
	ChannelID        int64
	ChannelName      string
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	ExtraUsage       json.RawMessage
	StatusCode       int
	LatencyMs        int64
	IsRetry          bool
	SourceIP         string
	UsageIncomplete  bool
	Status           string
	SKUCode          string
	ResourceID       string
	CreatedAt        time.Time
	OwnerUserID      int64
	OwnerName        string
}

type UsageQuery struct {
	TenantID    int64
	TokenID     int64
	ChannelID   int64
	Model       string
	RequestID   string
	From        time.Time
	To          time.Time
	Page        int
	PageSize    int
	OwnerUserID int64
	// SuccessOnly keeps 2xx/3xx rows with complete usage (same gate as billing settle).
	SuccessOnly bool
}

type MemberMonthUsage struct {
	UserID    int64
	Name      string
	Email     string
	Requests  int64
	Tokens    int64
	BudgetSet bool
	Spent     string
}

func (s *Store) InsertUsageEvent(ev usage.Event) error {
	em := usage.NewMySQLEmitter(s.DB, nil)
	return em.Emit(nil, ev)
}

func (s *Store) GetUsageEvent(requestID string) (UsageRow, error) {
	row := s.DB.QueryRow(usageSelect+" WHERE e.request_id = ?", requestID)
	return scanUsage(row)
}

// resourceSampleWhere selects metering rows that belong to one resource
// instance. tenant_id 0 is an unattributed sample the collector wrote before
// it could resolve the tenant; rows explicitly tagged to another tenant stay out.
func resourceSampleWhere(resourceID string, tenantID int64) (string, []any) {
	return " WHERE e.resource_id = ? AND (e.tenant_id = ? OR e.tenant_id = 0)", []any{strings.TrimSpace(resourceID), tenantID}
}

// ListResourceUsageSamples returns usage_event rows for one instance, newest first.
// An instance with no rows yields an empty slice and total 0, not an error.
func (s *Store) ListResourceUsageSamples(resourceID string, tenantID int64, page, pageSize int) ([]UsageRow, int64, error) {
	where, args := resourceSampleWhere(resourceID, tenantID)
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM usage_event e`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 50 {
		pageSize = 50
	}
	args = append(args, pageSize, (page-1)*pageSize)
	rows, err := s.DB.Query(usageSelect+where+` ORDER BY e.created_at DESC, e.request_id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]UsageRow, 0)
	for rows.Next() {
		item, err := scanUsage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) ListUsageEvents(q UsageQuery) ([]UsageRow, int64, error) {
	where, args := usageWhere(q)
	var total int64
	countFrom := ` FROM usage_event e`
	if q.OwnerUserID > 0 {
		countFrom += ` LEFT JOIN token tk ON tk.id = e.token_id`
	}
	countSQL := `SELECT COUNT(*)` + countFrom + where
	if err := s.DB.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	page, size := q.Page, q.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	args = append(args, size, (page-1)*size)
	rows, err := s.DB.Query(usageSelect+where+` ORDER BY e.created_at DESC, e.request_id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]UsageRow, 0)
	for rows.Next() {
		item, err := scanUsage(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

const usageSelect = `
	SELECT e.request_id, e.tenant_id, IFNULL(t.name, ''), e.token_id, IFNULL(tk.token_prefix, ''),
	       e.model, IFNULL(e.channel_id, 0), IFNULL(c.name, ''),
	       e.prompt_tokens, e.completion_tokens, e.total_tokens, e.extra_usage,
	       e.status_code, e.latency_ms, e.is_retry, IFNULL(e.source_ip, ''), e.usage_incomplete,
	       IFNULL(e.status, 'collected'), IFNULL(e.sku_code, ''), IFNULL(e.resource_id, ''), e.created_at,
	       IFNULL(tk.user_id, 0), IFNULL(NULLIF(ou.display_name, ''), IFNULL(ou.email, ''))
	FROM usage_event e
	LEFT JOIN tenant t ON t.id = e.tenant_id
	LEFT JOIN token tk ON tk.id = e.token_id
	LEFT JOIN channel c ON c.id = e.channel_id
	LEFT JOIN admin_user ou ON ou.id = tk.user_id`

func usageWhere(q UsageQuery) (string, []any) {
	parts := make([]string, 0, 8)
	args := make([]any, 0, 8)
	if q.TenantID > 0 {
		parts = append(parts, "e.tenant_id = ?")
		args = append(args, q.TenantID)
	}
	if q.TokenID > 0 {
		parts = append(parts, "e.token_id = ?")
		args = append(args, q.TokenID)
	}
	if q.OwnerUserID > 0 {
		parts = append(parts, "tk.user_id = ?")
		args = append(args, q.OwnerUserID)
	}
	if q.ChannelID > 0 {
		parts = append(parts, "e.channel_id = ?")
		args = append(args, q.ChannelID)
	}
	if m := strings.TrimSpace(q.Model); m != "" {
		parts = append(parts, "e.model = ?")
		args = append(args, m)
	}
	if rid := strings.TrimSpace(q.RequestID); rid != "" {
		parts = append(parts, "e.request_id = ?")
		args = append(args, rid)
	}
	if !q.From.IsZero() {
		parts = append(parts, "e.created_at >= ?")
		args = append(args, q.From.UTC())
	}
	if !q.To.IsZero() {
		parts = append(parts, "e.created_at <= ?")
		args = append(args, q.To.UTC())
	}
	if q.SuccessOnly {
		parts = append(parts, "e.status_code >= 200 AND e.status_code < 400")
		parts = append(parts, "e.usage_incomplete = 0")
	}
	if len(parts) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(parts, " AND "), args
}

func scanUsage(sc scanner) (UsageRow, error) {
	var row UsageRow
	var extra sql.NullString
	var retry, incomplete int
	err := sc.Scan(
		&row.RequestID, &row.TenantID, &row.TenantName, &row.TokenID, &row.TokenPrefix,
		&row.Model, &row.ChannelID, &row.ChannelName,
		&row.PromptTokens, &row.CompletionTokens, &row.TotalTokens, &extra,
		&row.StatusCode, &row.LatencyMs, &retry, &row.SourceIP, &incomplete,
		&row.Status, &row.SKUCode, &row.ResourceID, &row.CreatedAt,
		&row.OwnerUserID, &row.OwnerName,
	)
	if err != nil {
		return UsageRow{}, err
	}
	row.IsRetry = retry != 0
	row.UsageIncomplete = incomplete != 0
	if extra.Valid && extra.String != "" && extra.String != "null" {
		row.ExtraUsage = json.RawMessage(extra.String)
	}
	return row, nil
}

func (s *Store) ListMemberMonthUsage(tenantID, ownerUserID int64, month string) ([]MemberMonthUsage, error) {
	start, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, err
	}
	from := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 1, 0)
	rows, err := s.DB.Query(`
		SELECT u.id,
		       IFNULL(NULLIF(u.display_name, ''), IFNULL(u.email, '')),
		       IFNULL(u.email, ''),
		       COUNT(e.request_id),
		       IFNULL(SUM(e.total_tokens), 0),
		       IFNULL(sb.id, 0),
		       IFNULL(CAST(su.spent AS CHAR), '0')
		FROM user_tenant_binding b
		JOIN admin_user u ON u.id = b.user_id
		LEFT JOIN token tk ON tk.tenant_id = b.tenant_id AND tk.user_id = u.id
		LEFT JOIN usage_event e ON e.token_id = tk.id AND e.tenant_id = b.tenant_id
		  AND e.created_at >= ? AND e.created_at < ?
		  AND e.status_code >= 200 AND e.status_code < 400 AND e.usage_incomplete = 0
		LEFT JOIN spend_budget sb ON sb.tenant_id = b.tenant_id AND sb.scope = 'member' AND sb.scope_id = u.id AND sb.period = 'monthly'
		LEFT JOIN spend_budget_usage su ON su.budget_id = sb.id AND su.period_key = ?
		WHERE b.tenant_id = ? AND (? = 0 OR u.id = ?)
		GROUP BY u.id, u.display_name, u.email, sb.id, su.spent
		ORDER BY u.id ASC`, from, to, month, tenantID, ownerUserID, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MemberMonthUsage, 0)
	for rows.Next() {
		var row MemberMonthUsage
		var budgetID int64
		if err := rows.Scan(&row.UserID, &row.Name, &row.Email, &row.Requests, &row.Tokens, &budgetID, &row.Spent); err != nil {
			return nil, err
		}
		row.BudgetSet = budgetID > 0
		row.Spent = strings.TrimSpace(row.Spent)
		out = append(out, row)
	}
	return out, rows.Err()
}
