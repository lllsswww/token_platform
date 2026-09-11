package usage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/redis/go-redis/v9"
)

const seenKeyPrefix = "usage:seen:"
const seenTTL = 24 * time.Hour

// MySQLEmitter writes usage_event. Duplicate request_id is ignored.
type MySQLEmitter struct {
	DB  *sql.DB
	RDB *redis.Client
}

func NewMySQLEmitter(db *sql.DB, rdb *redis.Client) *MySQLEmitter {
	return &MySQLEmitter{DB: db, RDB: rdb}
}

func (e *MySQLEmitter) Emit(ctx context.Context, ev Event) error {
	if e == nil || e.DB == nil {
		return errors.New("usage mysql emitter not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	created := ev.CreatedAt.UTC()
	if created.IsZero() {
		created = time.Now().UTC()
	}
	extra := ev.ExtraUsage
	if len(extra) == 0 {
		extra = ReservedExtra(nil)
	}
	_, err := e.DB.ExecContext(ctx, `
		INSERT INTO usage_event (
			request_id, tenant_id, token_id, model, channel_id,
			prompt_tokens, completion_tokens, total_tokens, extra_usage,
			status_code, latency_ms, is_retry, source_ip, usage_incomplete,
			status, sku_code, resource_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.RequestID, ev.TenantID, ev.TokenID, ev.Model, nullID(ev.ChannelID),
		ev.PromptTokens, ev.CompletionTokens, ev.TotalTokens, []byte(extra),
		ev.StatusCode, ev.LatencyMs, boolToInt(ev.IsRetry), nullStr(ev.SourceIP),
		boolToInt(ev.UsageIncomplete), "collected", nullStr(ev.SKUCode), nullStr(ev.ResourceID), created,
	)
	if IsDuplicate(err) {
		e.markSeen(ctx, ev.RequestID)
		return nil
	}
	if err != nil {
		return err
	}
	e.markSeen(ctx, ev.RequestID)
	return nil
}

func (e *MySQLEmitter) markSeen(ctx context.Context, requestID string) {
	if e.RDB == nil || requestID == "" {
		return
	}
	_ = e.RDB.Set(ctx, seenKeyPrefix+requestID, 1, seenTTL).Err()
}

func IsDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
