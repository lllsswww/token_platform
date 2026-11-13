package store

import (
	"fmt"
	"strings"
	"time"
)

// Usage summary groups. day and hour bucket by created_at shifted by TZOffsetMin;
// model and tenant rank by total tokens and keep the top Limit rows.
const (
	UsageGroupDay    = "day"
	UsageGroupHour   = "hour"
	UsageGroupModel  = "model"
	UsageGroupTenant = "tenant"
)

// UsageSummaryQuery selects billable successful calls (status 2xx/3xx, usage
// complete: the same gate the billing settlement uses) in [From, To].
type UsageSummaryQuery struct {
	Group       string
	TenantID    int64 // 0 = every tenant (platform only; the caller scopes it)
	OwnerUserID int64 // >0 = only tokens owned by this member
	From        time.Time
	To          time.Time
	TZOffsetMin int // minutes east of UTC, used by day and hour only
	Limit       int // model and tenant only; default 10
}

// UsageSummaryRow is one group. For day and hour Key is the local bucket
// ("2006-01-02" or "2006-01-02T15"); for model it is the model name; for tenant
// it is the tenant id with TenantName filled in.
type UsageSummaryRow struct {
	Key              string
	TenantID         int64
	TenantName       string
	Requests         int64
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
}

// UsageSummary aggregates in SQL instead of shipping detail rows to the caller.
// Totals always cover the whole window, so for model and tenant the rows plus
// (Totals minus their sum) account for every request.
func (s *Store) UsageSummary(q UsageSummaryQuery) ([]UsageSummaryRow, UsageSummaryRow, error) {
	var totals UsageSummaryRow
	totalsSQL, totalsArgs, groupSQL, groupArgs, err := usageSummarySQL(q, s.clockShiftMin(q.To))
	if err != nil {
		return nil, totals, err
	}
	if err := s.DB.QueryRow(totalsSQL, totalsArgs...).Scan(
		&totals.Requests, &totals.PromptTokens, &totals.CompletionTokens, &totals.TotalTokens,
	); err != nil {
		return nil, totals, err
	}
	rows, err := s.DB.Query(groupSQL, groupArgs...)
	if err != nil {
		return nil, totals, err
	}
	defer rows.Close()
	out := make([]UsageSummaryRow, 0)
	for rows.Next() {
		var row UsageSummaryRow
		if err := rows.Scan(
			&row.Key, &row.TenantID, &row.TenantName,
			&row.Requests, &row.PromptTokens, &row.CompletionTokens, &row.TotalTokens,
		); err != nil {
			return nil, totals, err
		}
		out = append(out, row)
	}
	return out, totals, rows.Err()
}

// clockShiftMin is the offset, in minutes east of UTC, of the zone the driver
// stores DATETIME values in, at time t.
func (s *Store) clockShiftMin(t time.Time) int {
	if s.Loc == nil {
		return 0
	}
	_, sec := t.In(s.Loc).Zone()
	return sec / 60
}

// usageSummarySQL builds the two statements UsageSummary runs: the window
// totals and the grouped rows. Everything the caller controls travels in
// arguments, never in the SQL text.
func usageSummarySQL(q UsageSummaryQuery, storedOffsetMin int) (totalsSQL string, totalsArgs []any, groupSQL string, groupArgs []any, err error) {
	where, whereArgs := usageWhere(UsageQuery{
		TenantID:    q.TenantID,
		OwnerUserID: q.OwnerUserID,
		From:        q.From,
		To:          q.To,
		SuccessOnly: true,
	})
	from := ` FROM usage_event e`
	if q.OwnerUserID > 0 {
		from += ` LEFT JOIN token tk ON tk.id = e.token_id`
	}
	const sums = `COUNT(*), IFNULL(SUM(e.prompt_tokens), 0), IFNULL(SUM(e.completion_tokens), 0), IFNULL(SUM(e.total_tokens), 0)`

	totalsSQL = `SELECT ` + sums + from + where
	totalsArgs = whereArgs

	limit := q.Limit
	if limit < 1 || limit > 50 {
		limit = 10
	}
	switch q.Group {
	case UsageGroupDay, UsageGroupHour:
		layout := "%Y-%m-%d"
		if q.Group == UsageGroupHour {
			layout = "%Y-%m-%dT%H"
		}
		groupSQL = `SELECT DATE_FORMAT(DATE_ADD(e.created_at, INTERVAL ? MINUTE), '` + layout + `') AS k, 0, '', ` + sums +
			from + where + ` GROUP BY k ORDER BY k ASC`
		// Stored values are clock times in the driver zone (storedOffsetMin east of
		// UTC); shift them to UTC first, then to the caller's zone.
		groupArgs = append([]any{q.TZOffsetMin - storedOffsetMin}, whereArgs...)
	case UsageGroupModel:
		groupSQL = `SELECT e.model AS k, 0, '', ` + sums + from + where +
			` GROUP BY e.model ORDER BY SUM(e.total_tokens) DESC, e.model ASC LIMIT ?`
		groupArgs = append(append([]any{}, whereArgs...), limit)
	case UsageGroupTenant:
		// The tenant join goes right after FROM; the optional token join follows it.
		groupSQL = `SELECT CAST(e.tenant_id AS CHAR) AS k, e.tenant_id, IFNULL(t.name, ''), ` + sums +
			strings.Replace(from, ` FROM usage_event e`, ` FROM usage_event e LEFT JOIN tenant t ON t.id = e.tenant_id`, 1) + where +
			` GROUP BY e.tenant_id, t.name ORDER BY SUM(e.total_tokens) DESC, e.tenant_id ASC LIMIT ?`
		groupArgs = append(append([]any{}, whereArgs...), limit)
	default:
		err = fmt.Errorf("unknown usage group %q", q.Group)
	}
	return totalsSQL, totalsArgs, groupSQL, groupArgs, err
}
