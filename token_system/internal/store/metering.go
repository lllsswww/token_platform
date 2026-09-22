package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"token_system/internal/usage"
)

type UsageRecord struct {
	ID           int64
	TenantID     int64
	TenantName   string
	Model        string
	ChannelID    int64
	ChannelName  string
	PeriodStart  time.Time
	PeriodEnd    time.Time
	RequestCount int64
	TotalTokens  int64
	UpdatedAt    time.Time
}

type UsageRecordQuery struct {
	TenantID  int64
	ChannelID int64
	Model     string
	From      time.Time
	To        time.Time
	Page      int
	PageSize  int
}

type DeadLetter struct {
	ID           int64
	RequestID    string
	TenantID     int64
	Payload      json.RawMessage
	ErrorMessage string
	RetryCount   int
	CreatedAt    time.Time
	ReplayedAt   *time.Time
}

// InsertCollectedEvent writes a request-level event. inserted=false on duplicate request_id.
func (s *Store) InsertCollectedEvent(ctx context.Context, ev usage.Event) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ev.Normalize()
	extra := ev.ExtraUsage
	if len(extra) == 0 {
		extra = usage.ReservedExtra(nil)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO usage_event (
			request_id, tenant_id, token_id, model, channel_id,
			prompt_tokens, completion_tokens, total_tokens, extra_usage,
			status_code, latency_ms, is_retry, source_ip, usage_incomplete,
			status, sku_code, resource_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'collected', ?, ?, ?)`,
		ev.RequestID, ev.TenantID, ev.TokenID, ev.Model, nullInt64(ev.ChannelID),
		ev.PromptTokens, ev.CompletionTokens, ev.TotalTokens, []byte(extra),
		ev.StatusCode, ev.LatencyMs, boolInt(ev.IsRetry), nullString(ev.SourceIP),
		boolInt(ev.UsageIncomplete), nullString(ev.SKUCode), nullString(ev.ResourceID), ev.CreatedAt,
	)
	if isDup(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) IncrementHourly(ctx context.Context, ev usage.Event) error {
	if ctx == nil {
		ctx = context.Background()
	}
	start, end := s.meterWindowFor(ev.TenantID, ev.CreatedAt)
	channelID := ev.ChannelID
	if channelID < 0 {
		channelID = 0
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO usage_record (
			tenant_id, model, channel_id, period_start, period_end, request_count, total_tokens
		) VALUES (?, ?, ?, ?, ?, 1, ?)
		ON DUPLICATE KEY UPDATE
			request_count = request_count + 1,
			total_tokens = total_tokens + VALUES(total_tokens),
			updated_at = CURRENT_TIMESTAMP(3)`,
		ev.TenantID, ev.Model, channelID, start, end, ev.TotalTokens,
	)
	return err
}

func (s *Store) CollectEvent(ctx context.Context, ev usage.Event) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()

	ev.Normalize()
	extra := ev.ExtraUsage
	if len(extra) == 0 {
		extra = usage.ReservedExtra(nil)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_event (
			request_id, tenant_id, token_id, model, channel_id,
			prompt_tokens, completion_tokens, total_tokens, extra_usage,
			status_code, latency_ms, is_retry, source_ip, usage_incomplete,
			status, sku_code, resource_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'collected', ?, ?, ?)`,
		ev.RequestID, ev.TenantID, ev.TokenID, ev.Model, nullInt64(ev.ChannelID),
		ev.PromptTokens, ev.CompletionTokens, ev.TotalTokens, []byte(extra),
		ev.StatusCode, ev.LatencyMs, boolInt(ev.IsRetry), nullString(ev.SourceIP),
		boolInt(ev.UsageIncomplete), nullString(ev.SKUCode), nullString(ev.ResourceID), ev.CreatedAt,
	)
	if isDup(err) {
		_ = tx.Rollback()
		return false, nil
	}
	if err != nil {
		return false, err
	}
	start, end := s.meterWindowFor(ev.TenantID, ev.CreatedAt)
	channelID := ev.ChannelID
	if channelID < 0 {
		channelID = 0
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_record (
			tenant_id, model, channel_id, period_start, period_end, request_count, total_tokens
		) VALUES (?, ?, ?, ?, ?, 1, ?)
		ON DUPLICATE KEY UPDATE
			request_count = request_count + 1,
			total_tokens = total_tokens + VALUES(total_tokens),
			updated_at = CURRENT_TIMESTAMP(3)`,
		ev.TenantID, ev.Model, channelID, start, end, ev.TotalTokens,
	)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func HourWindow(t time.Time) (time.Time, time.Time) {
	return MeterWindow(t, "hourly")
}

func MeterWindow(t time.Time, window string) (time.Time, time.Time) {
	if t.IsZero() {
		t = time.Now()
	}
	t = t.UTC()
	if NormalizeMeteringWindow(window) == "minutely" {
		start := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
		return start, start.Add(time.Minute)
	}
	start := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, time.UTC)
	return start, start.Add(time.Hour)
}

func (s *Store) meterWindowFor(tenantID int64, t time.Time) (time.Time, time.Time) {
	window := "hourly"
	if s != nil {
		window = s.TenantMeteringWindow(tenantID)
	}
	return MeterWindow(t, window)
}

func (s *Store) ListUsageEventsForRecord(rec UsageRecord, page, pageSize int) ([]UsageRow, int64, error) {
	where := ` WHERE e.tenant_id = ? AND e.model = ? AND e.created_at >= ? AND e.created_at < ?`
	args := []any{rec.TenantID, rec.Model, rec.PeriodStart, rec.PeriodEnd}
	if rec.ChannelID > 0 {
		where += ` AND e.channel_id = ?`
		args = append(args, rec.ChannelID)
	} else {
		where += ` AND (e.channel_id IS NULL OR e.channel_id = 0)`
	}
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM usage_event e`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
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

func (s *Store) GetUsageRecord(id int64) (UsageRecord, error) {
	row := s.DB.QueryRow(usageRecordSelect+" WHERE r.id = ?", id)
	return scanUsageRecord(row)
}

func (s *Store) ListUsageRecords(q UsageRecordQuery) ([]UsageRecord, int64, error) {
	where, args := usageRecordWhere(q)
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM usage_record r`+where, args...).Scan(&total); err != nil {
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
	rows, err := s.DB.Query(usageRecordSelect+where+` ORDER BY r.period_start DESC, r.id DESC LIMIT ? OFFSET ?`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]UsageRecord, 0)
	for rows.Next() {
		item, err := scanUsageRecord(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) InsertDeadLetter(ctx context.Context, row DeadLetter) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	payload := row.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	res, err := s.DB.ExecContext(ctx, `
		INSERT INTO usage_event_dlt (request_id, tenant_id, payload, error_message, retry_count)
		VALUES (?, ?, ?, ?, ?)`,
		row.RequestID, row.TenantID, []byte(payload), clipErr(row.ErrorMessage), row.RetryCount,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) CountOpenDeadLetters() (int64, error) {
	var n int64
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM usage_event_dlt WHERE replayed_at IS NULL`).Scan(&n)
	return n, err
}

func (s *Store) ListDeadLetters(openOnly bool, page, pageSize int) ([]DeadLetter, int64, error) {
	where := ""
	if openOnly {
		where = " WHERE replayed_at IS NULL"
	}
	var total int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM usage_event_dlt` + where).Scan(&total); err != nil {
		return nil, 0, err
	}
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	rows, err := s.DB.Query(`
		SELECT id, request_id, tenant_id, payload, error_message, retry_count, created_at, replayed_at
		FROM usage_event_dlt`+where+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`,
		pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]DeadLetter, 0)
	for rows.Next() {
		item, err := scanDeadLetter(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, item)
	}
	return out, total, rows.Err()
}

func (s *Store) LatestDeadLetter(requestID string) (DeadLetter, error) {
	row := s.DB.QueryRow(`
		SELECT id, request_id, tenant_id, payload, error_message, retry_count, created_at, replayed_at
		FROM usage_event_dlt WHERE request_id = ? ORDER BY id DESC LIMIT 1`, requestID)
	return scanDeadLetter(row)
}

func (s *Store) MarkDeadLetterReplayed(id int64) error {
	_, err := s.DB.Exec(`UPDATE usage_event_dlt SET replayed_at = CURRENT_TIMESTAMP(3) WHERE id = ?`, id)
	return err
}

const usageRecordSelect = `
	SELECT r.id, r.tenant_id, IFNULL(t.name, ''), r.model, r.channel_id, IFNULL(c.name, ''),
	       r.period_start, r.period_end, r.request_count, r.total_tokens, r.updated_at
	FROM usage_record r
	LEFT JOIN tenant t ON t.id = r.tenant_id
	LEFT JOIN channel c ON c.id = r.channel_id`

func usageRecordWhere(q UsageRecordQuery) (string, []any) {
	parts := make([]string, 0, 6)
	args := make([]any, 0, 6)
	if q.TenantID > 0 {
		parts = append(parts, "r.tenant_id = ?")
		args = append(args, q.TenantID)
	}
	if q.ChannelID > 0 {
		parts = append(parts, "r.channel_id = ?")
		args = append(args, q.ChannelID)
	}
	if m := strings.TrimSpace(q.Model); m != "" {
		parts = append(parts, "r.model = ?")
		args = append(args, m)
	}
	if !q.From.IsZero() {
		parts = append(parts, "r.period_start >= ?")
		args = append(args, q.From.UTC())
	}
	if !q.To.IsZero() {
		parts = append(parts, "r.period_start < ?")
		args = append(args, q.To.UTC())
	}
	if len(parts) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(parts, " AND "), args
}

func scanUsageRecord(sc scanner) (UsageRecord, error) {
	var row UsageRecord
	err := sc.Scan(
		&row.ID, &row.TenantID, &row.TenantName, &row.Model, &row.ChannelID, &row.ChannelName,
		&row.PeriodStart, &row.PeriodEnd, &row.RequestCount, &row.TotalTokens, &row.UpdatedAt,
	)
	return row, err
}

func scanDeadLetter(sc scanner) (DeadLetter, error) {
	var row DeadLetter
	var payload sql.NullString
	var replayed sql.NullTime
	err := sc.Scan(&row.ID, &row.RequestID, &row.TenantID, &payload, &row.ErrorMessage, &row.RetryCount, &row.CreatedAt, &replayed)
	if err != nil {
		return DeadLetter{}, err
	}
	if payload.Valid && payload.String != "" && payload.String != "null" {
		row.Payload = json.RawMessage(payload.String)
	}
	if replayed.Valid {
		t := replayed.Time
		row.ReplayedAt = &t
	}
	return row, nil
}

func nullInt64(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func clipErr(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1024 {
		return s[:1024]
	}
	return s
}

func isDup(err error) bool {
	return usage.IsDuplicate(err)
}
