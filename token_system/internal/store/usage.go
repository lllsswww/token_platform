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

func (s *Store) InsertUsageEvent(ev usage.Event) error {
	em := usage.NewMySQLEmitter(s.DB, nil)
	return em.Emit(nil, ev)
}

func (s *Store) GetUsageEvent(requestID string) (UsageRow, error) {
	row := s.DB.QueryRow(usageSelect+" WHERE e.request_id = ?", requestID)
	return scanUsage(row)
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
	       IFNULL(e.status, 'collected'), IFNULL(e.sku_code, ''), IFNULL(e.resource_id, ''), e.created_at
	FROM usage_event e
	LEFT JOIN tenant t ON t.id = e.tenant_id
	LEFT JOIN token tk ON tk.id = e.token_id
	LEFT JOIN channel c ON c.id = e.channel_id`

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
