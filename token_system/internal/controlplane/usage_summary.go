package controlplane

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// GET /usage/summary?group=day|hour|model|tenant&from=&to=&tz_offset=&limit=&tenant_id=
//
// Aggregates billable successful calls in SQL (status 2xx/3xx, usage complete),
// so a dashboard never has to download detail rows and count them itself.
// Tenant accounts only ever see their own tenant; a member account (tenant_user)
// only sees the tokens it owns.
//
// The window is widened to whole minutes (from rounds down, to rounds up and is
// never later than now) so that two dashboards opened within the same minute
// share one cache entry; the response echoes the window that was really used.

const (
	usageSummaryTTL      = 45 * time.Second
	usageSummaryMaxRows  = 50
	usageSummaryDefLimit = 10
	// A day chart reads at most about three months, an hour chart about a week.
	usageSummaryMaxDays      = 93
	usageSummaryMaxHourSpan  = 8 * 24 * time.Hour
	usageSummaryDefaultSpan  = 7 * 24 * time.Hour
	usageSummaryMemoryLimit  = 512
	usageSummaryRedisTimeout = 300 * time.Millisecond
	usageSummaryCachePrefix  = "cp:usage:summary:"
)

type usageSummaryItem struct {
	Key              string `json:"key"`
	Label            string `json:"label,omitempty"`
	TenantID         int64  `json:"tenant_id,omitempty"`
	Requests         int64  `json:"requests"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
}

type usageSummaryBody struct {
	Group       string             `json:"group"`
	From        string             `json:"from"`
	To          string             `json:"to"`
	TZOffsetMin int                `json:"tz_offset_min"`
	Items       []usageSummaryItem `json:"items"`
	// Others is the part of Totals that the top-N rows of a model or tenant
	// summary leave out; absent when nothing is left out.
	Others      *usageSummaryItem `json:"others,omitempty"`
	Totals      usageSummaryItem  `json:"totals"`
	GeneratedAt string            `json:"generated_at"`
}

func ceilMinute(t time.Time) time.Time {
	f := t.Truncate(time.Minute)
	if f.Before(t) {
		f = f.Add(time.Minute)
	}
	return f
}

func summaryItem(r store.UsageSummaryRow) usageSummaryItem {
	return usageSummaryItem{
		Key: r.Key, TenantID: r.TenantID, Label: r.TenantName,
		Requests: r.Requests, PromptTokens: r.PromptTokens,
		CompletionTokens: r.CompletionTokens, TotalTokens: r.TotalTokens,
	}
}

func (s *Server) usageSummary(c *gin.Context) {
	group := strings.ToLower(strings.TrimSpace(c.Query("group")))
	if group == "" {
		group = store.UsageGroupDay
	}
	switch group {
	case store.UsageGroupDay, store.UsageGroupHour, store.UsageGroupModel, store.UsageGroupTenant:
	default:
		failCode(c, http.StatusBadRequest, "group 只能是 day、hour、model 或 tenant", "INVALID_FILTER")
		return
	}

	q := store.UsageSummaryQuery{Group: group}
	var ok bool
	if q.TenantID, ok = optionalInt64Query(c, "tenant_id"); !ok {
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		if q.TenantID != 0 && q.TenantID != scopeID {
			fail(c, http.StatusForbidden, "outside data scope")
			return
		}
		q.TenantID = scopeID
	}
	if owner, restricted := employeeOwner(c); restricted {
		q.OwnerUserID = owner
	}

	if raw := strings.TrimSpace(c.Query("tz_offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		// UTC-12:00 .. UTC+14:00 covers every civil time zone.
		if err != nil || n < -12*60 || n > 14*60 {
			failCode(c, http.StatusBadRequest, "tz_offset 是相对 UTC 的分钟数，范围 -720 到 840", "INVALID_FILTER")
			return
		}
		q.TZOffsetMin = n
	}
	if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			failCode(c, http.StatusBadRequest, "limit 必须是正整数", "INVALID_FILTER")
			return
		}
		if n > usageSummaryMaxRows {
			n = usageSummaryMaxRows
		}
		q.Limit = n
	} else {
		q.Limit = usageSummaryDefLimit
	}

	now := s.now()
	to, ok := optionalTimeQuery(c, "to")
	if !ok {
		return
	}
	from, ok := optionalTimeQuery(c, "from")
	if !ok {
		return
	}
	nowCeil := ceilMinute(now.UTC())
	if to.IsZero() {
		to = nowCeil
	}
	to = ceilMinute(to.UTC())
	if to.After(nowCeil) {
		to = nowCeil
	}
	if from.IsZero() {
		from = to.Add(-usageSummaryDefaultSpan)
	}
	from = from.UTC().Truncate(time.Minute)
	if !to.After(from) {
		failCode(c, http.StatusBadRequest, "from 必须早于 to", "INVALID_FILTER")
		return
	}
	span := to.Sub(from)
	switch {
	case group == store.UsageGroupHour && span > usageSummaryMaxHourSpan:
		failCode(c, http.StatusBadRequest, "按小时汇总的时间范围不能超过 8 天", "INVALID_FILTER")
		return
	case span > usageSummaryMaxDays*24*time.Hour:
		failCode(c, http.StatusBadRequest, "时间范围不能超过 93 天", "INVALID_FILTER")
		return
	}
	q.From, q.To = from, to

	key := fmt.Sprintf("g=%s|t=%d|o=%d|f=%d|to=%d|tz=%d|l=%d",
		group, q.TenantID, q.OwnerUserID, from.Unix(), to.Unix(), q.TZOffsetMin, q.Limit)
	raw, hit, err := s.usageSummaryCache().fetch(c.Request.Context(), s.Redis, key, func() ([]byte, error) {
		return s.buildUsageSummary(q, now)
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if hit {
		c.Header("X-Cache", "HIT")
	} else {
		c.Header("X-Cache", "MISS")
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", raw)
}

func (s *Server) buildUsageSummary(q store.UsageSummaryQuery, now time.Time) ([]byte, error) {
	rows, totals, err := s.Store.UsageSummary(q)
	if err != nil {
		return nil, err
	}
	body := usageSummaryBody{
		Group:       q.Group,
		From:        q.From.Format(time.RFC3339),
		To:          q.To.Format(time.RFC3339),
		TZOffsetMin: q.TZOffsetMin,
		Totals:      summaryItem(totals),
		GeneratedAt: now.UTC().Format(time.RFC3339),
	}
	body.Totals.Key = "total"
	switch q.Group {
	case store.UsageGroupDay, store.UsageGroupHour:
		body.Items = fillUsageBuckets(rows, q)
	default:
		body.Items = make([]usageSummaryItem, 0, len(rows))
		var rest usageSummaryItem
		rest = body.Totals
		rest.Key = "others"
		rest.Label = "其他"
		for _, r := range rows {
			it := summaryItem(r)
			if q.Group == store.UsageGroupModel {
				it.Label = r.Key
			} else if it.Label == "" {
				it.Label = fmt.Sprintf("租户 #%d", r.TenantID)
			}
			body.Items = append(body.Items, it)
			rest.Requests -= it.Requests
			rest.PromptTokens -= it.PromptTokens
			rest.CompletionTokens -= it.CompletionTokens
			rest.TotalTokens -= it.TotalTokens
		}
		if rest.Requests > 0 {
			body.Others = &rest
		}
	}
	return json.Marshal(body)
}

// fillUsageBuckets returns one item per day or hour of the window, in order,
// with zeros where nothing happened, so the chart needs no gap handling.
func fillUsageBuckets(rows []store.UsageSummaryRow, q store.UsageSummaryQuery) []usageSummaryItem {
	byKey := make(map[string]store.UsageSummaryRow, len(rows))
	for _, r := range rows {
		byKey[r.Key] = r
	}
	step, layout, labelLayout := 24*time.Hour, "2006-01-02", "1/2"
	if q.Group == store.UsageGroupHour {
		step, layout, labelLayout = time.Hour, "2006-01-02T15", "15:00"
	}
	offset := time.Duration(q.TZOffsetMin) * time.Minute
	// Work in "local clock" time: UTC with the offset added.
	start := q.From.Add(offset).Truncate(step)
	end := q.To.Add(offset)
	out := make([]usageSummaryItem, 0)
	for t := start; !t.After(end); t = t.Add(step) {
		k := t.Format(layout)
		r := byKey[k]
		out = append(out, usageSummaryItem{
			Key: k, Label: t.Format(labelLayout),
			Requests: r.Requests, PromptTokens: r.PromptTokens,
			CompletionTokens: r.CompletionTokens, TotalTokens: r.TotalTokens,
		})
	}
	return out
}

// ---- cache -----------------------------------------------------------------

// usageSummaryStore keeps serialized responses for usageSummaryTTL. Redis is
// used when configured and reachable (so every replica shares the entry); any
// Redis error falls back to a bounded in-process map, never to a failure.
type usageSummaryStore struct {
	mu       sync.Mutex
	mem      map[string]memEntry
	inflight map[string]*summaryCall
	ttl      time.Duration
	now      func() time.Time
}

type memEntry struct {
	raw     []byte
	expires time.Time
}

type summaryCall struct {
	done chan struct{}
	raw  []byte
	err  error
}

func (s *Server) usageSummaryCache() *usageSummaryStore {
	s.usageCacheOnce.Do(func() {
		s.usageCache = &usageSummaryStore{
			mem:      map[string]memEntry{},
			inflight: map[string]*summaryCall{},
			ttl:      usageSummaryTTL,
			now:      s.now,
		}
	})
	return s.usageCache
}

func summaryCacheKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return usageSummaryCachePrefix + hex.EncodeToString(sum[:])
}

// fetch returns the cached bytes for key, or calls build once (concurrent
// callers for the same key wait for that one call) and caches the result.
func (st *usageSummaryStore) fetch(ctx context.Context, rdb *redis.Client, key string, build func() ([]byte, error)) ([]byte, bool, error) {
	if raw, ok := st.get(ctx, rdb, key); ok {
		return raw, true, nil
	}
	st.mu.Lock()
	if call, running := st.inflight[key]; running {
		st.mu.Unlock()
		select {
		case <-call.done:
			// Shared another caller's result: this caller did not query.
			return call.raw, call.err == nil, call.err
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
	call := &summaryCall{done: make(chan struct{})}
	st.inflight[key] = call
	st.mu.Unlock()

	// Waiters must never see an empty success if build panics.
	call.err = errSummaryAborted
	defer func() {
		st.mu.Lock()
		delete(st.inflight, key)
		st.mu.Unlock()
		close(call.done)
	}()

	// Another caller may have finished between our miss and our registration.
	if raw, ok := st.get(ctx, rdb, key); ok {
		call.raw, call.err = raw, nil
		return raw, true, nil
	}
	call.raw, call.err = build()
	if call.err == nil {
		st.set(ctx, rdb, key, call.raw)
	}
	return call.raw, false, call.err
}

var errSummaryAborted = errors.New("usage summary was not completed")

func (st *usageSummaryStore) get(ctx context.Context, rdb *redis.Client, key string) ([]byte, bool) {
	if rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, usageSummaryRedisTimeout)
		raw, err := rdb.Get(rctx, summaryCacheKey(key)).Bytes()
		cancel()
		if err == nil {
			return raw, true
		}
		if err == redis.Nil {
			return nil, false
		}
		// Redis is unreachable: fall through to the local map.
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	e, ok := st.mem[key]
	if !ok || !st.now().Before(e.expires) {
		delete(st.mem, key)
		return nil, false
	}
	return e.raw, true
}

func (st *usageSummaryStore) set(ctx context.Context, rdb *redis.Client, key string, raw []byte) {
	if rdb != nil {
		rctx, cancel := context.WithTimeout(ctx, usageSummaryRedisTimeout)
		err := rdb.Set(rctx, summaryCacheKey(key), raw, st.ttl).Err()
		cancel()
		if err == nil {
			return
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.mem) >= usageSummaryMemoryLimit {
		now := st.now()
		for k, e := range st.mem {
			if !now.Before(e.expires) {
				delete(st.mem, k)
			}
		}
		for k := range st.mem {
			if len(st.mem) < usageSummaryMemoryLimit {
				break
			}
			delete(st.mem, k)
		}
	}
	st.mem[key] = memEntry{raw: raw, expires: st.now().Add(st.ttl)}
}
