package gwctx

import (
	"context"
	"time"

	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

const (
	RequestIDKey       = "gw_request_id"
	RawBodyKey         = "gw_raw_body"
	PublicModelKey     = "gw_public_model"
	TargetKey          = "gw_route_target"
	TenantIDKey        = "gw_tenant_id"
	TokenIDKey         = "gw_token_id"
	UserIDKey          = "gw_user_id"
	DegradedToKey      = "gw_degraded_to"
	StartAtKey         = "gw_start_at"
	EstimatedTokensKey = "gw_est_tokens"
	RateWindowKey      = "gw_rate_window"
	IsRetryKey         = "gw_is_retry"
	HoldIDKey          = "gw_hold_id"
	InternalStepKey    = "gw_internal_step"
	ParentRequestIDKey = "gw_parent_request_id"
	TokenPrefixKey     = "gw_token_prefix"
	TokenPendingKey    = "gw_token_pending"
	GateKey            = "gw_gate"
	MarksKey           = "gw_marks"
	// Response cache. A hit carries the replay; a miss carries only the fill key.
	ResponseCacheReplayKey  = "gw_resp_cache_replay"
	ResponseCacheFillKey    = "gw_resp_cache_fill"
	ResponseCacheRoleKey    = "gw_resp_cache_role"
	ResponseCacheDeleterKey = "gw_resp_cache_deleter"
	// FailoverLoopKey is set when this request may try more than one channel before writing.
	FailoverLoopKey  = "gw_failover_loop"
	ExecModelKey     = "gw_exec_model"
	CacheBypassKey   = "gw_cache_bypass"
	RouteSpansKey    = "gw_route_spans"
	RouteAttemptsKey = "gw_route_attempts"
)

const (
	RoleHit      = "hit"
	RoleMiss     = "miss"
	RoleCoalesce = "coalesce"
)

// Replay is one cached successful response. Key is the Redis key, used only to delete it.
type Replay struct {
	Key              string
	Status           int
	ContentType      string
	Stream           bool
	Body             []byte
	PromptTokens     int64
	CompletionTokens int64
	TotalTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	ReasoningTokens  int64
	ChannelID        int64
}

// ResponseCacheDeleter removes a key after output safety blocks a replay.
type ResponseCacheDeleter interface {
	Delete(ctx context.Context, key string) error
	NoteBlocked()
	NoteDeleteError()
}

func RequestID(c *gin.Context) string {
	v, _ := c.Get(RequestIDKey)
	s, _ := v.(string)
	return s
}

func RawBody(c *gin.Context) []byte {
	v, _ := c.Get(RawBodyKey)
	b, _ := v.([]byte)
	return b
}

func PublicModel(c *gin.Context) string {
	return c.GetString(PublicModelKey)
}

func Target(c *gin.Context) (snapshot.RouteTarget, bool) {
	v, ok := c.Get(TargetKey)
	if !ok {
		return snapshot.RouteTarget{}, false
	}
	t, ok := v.(snapshot.RouteTarget)
	return t, ok
}

func TenantID(c *gin.Context) int64 {
	v, _ := c.Get(TenantIDKey)
	id, _ := v.(int64)
	return id
}

func TokenID(c *gin.Context) int64 {
	v, _ := c.Get(TokenIDKey)
	id, _ := v.(int64)
	return id
}

func UserID(c *gin.Context) int64 {
	v, _ := c.Get(UserIDKey)
	id, _ := v.(int64)
	return id
}

func DegradedTo(c *gin.Context) string {
	return c.GetString(DegradedToKey)
}

func StartAt(c *gin.Context) time.Time {
	v, _ := c.Get(StartAtKey)
	t, _ := v.(time.Time)
	return t
}

func EstimatedTokens(c *gin.Context) int64 {
	v, _ := c.Get(EstimatedTokensKey)
	n, _ := v.(int64)
	return n
}

func RateWindow(c *gin.Context) string {
	return c.GetString(RateWindowKey)
}

func IsRetry(c *gin.Context) bool {
	v, _ := c.Get(IsRetryKey)
	b, _ := v.(bool)
	return b
}

func HoldID(c *gin.Context) string {
	return c.GetString(HoldIDKey)
}

func InternalStep(c *gin.Context) bool {
	v, _ := c.Get(InternalStepKey)
	b, _ := v.(bool)
	return b
}

func ParentRequestID(c *gin.Context) string {
	return c.GetString(ParentRequestIDKey)
}

func TokenPrefix(c *gin.Context) string {
	return c.GetString(TokenPrefixKey)
}

func TokenPending(c *gin.Context) bool {
	v, _ := c.Get(TokenPendingKey)
	b, _ := v.(bool)
	return b
}

func Gate(c *gin.Context) string {
	return c.GetString(GateKey)
}

func SetGate(c *gin.Context, name string) {
	c.Set(GateKey, name)
}

func SetReplay(c *gin.Context, hit Replay) {
	if c == nil {
		return
	}
	c.Set(ResponseCacheReplayKey, hit)
}

func ReplayOf(c *gin.Context) (Replay, bool) {
	if c == nil {
		return Replay{}, false
	}
	v, ok := c.Get(ResponseCacheReplayKey)
	if !ok {
		return Replay{}, false
	}
	hit, ok := v.(Replay)
	return hit, ok
}

func SetFillKey(c *gin.Context, key string) {
	if c == nil {
		return
	}
	c.Set(ResponseCacheFillKey, key)
}

func FillKey(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(ResponseCacheFillKey)
}

func SetResponseCacheRole(c *gin.Context, role string) {
	if c == nil {
		return
	}
	c.Set(ResponseCacheRoleKey, role)
}

func ResponseCacheRole(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(ResponseCacheRoleKey)
}

func SetResponseCacheDeleter(c *gin.Context, d ResponseCacheDeleter) {
	if c == nil || d == nil {
		return
	}
	c.Set(ResponseCacheDeleterKey, d)
}

func ResponseCacheDeleterOf(c *gin.Context) ResponseCacheDeleter {
	if c == nil {
		return nil
	}
	v, ok := c.Get(ResponseCacheDeleterKey)
	if !ok {
		return nil
	}
	d, _ := v.(ResponseCacheDeleter)
	return d
}

// RouteSpan is one route_attempt record. Attributes stay limited to these fields.
type RouteSpan struct {
	Attempt     int
	ChannelID   int64
	Priority    int
	Status      int
	Result      string
	CacheBypass string
	At          time.Time
	Duration    time.Duration
}

func SetFailoverLoop(c *gin.Context, on bool) {
	if c == nil {
		return
	}
	c.Set(FailoverLoopKey, on)
}

func FailoverLoop(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, _ := c.Get(FailoverLoopKey)
	on, _ := v.(bool)
	return on
}

func SetExecModel(c *gin.Context, model string) {
	if c == nil {
		return
	}
	c.Set(ExecModelKey, model)
}

func ExecModel(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if s := c.GetString(ExecModelKey); s != "" {
		return s
	}
	if alt := DegradedTo(c); alt != "" {
		return alt
	}
	return PublicModel(c)
}

func SetCacheBypass(c *gin.Context, reason string) {
	if c == nil || reason == "" {
		return
	}
	c.Set(CacheBypassKey, reason)
}

func CacheBypass(c *gin.Context) string {
	if c == nil {
		return ""
	}
	return c.GetString(CacheBypassKey)
}

func AddRouteSpan(c *gin.Context, sp RouteSpan) {
	if c == nil {
		return
	}
	cur := RouteSpans(c)
	cur = append(cur, sp)
	c.Set(RouteSpansKey, cur)
}

func RouteSpans(c *gin.Context) []RouteSpan {
	if c == nil {
		return nil
	}
	v, ok := c.Get(RouteSpansKey)
	if !ok {
		return nil
	}
	spans, _ := v.([]RouteSpan)
	return spans
}

func SetRouteAttempts(c *gin.Context, n int) {
	if c == nil {
		return
	}
	c.Set(RouteAttemptsKey, n)
}

func RouteAttempts(c *gin.Context) (int, bool) {
	if c == nil {
		return 0, false
	}
	v, ok := c.Get(RouteAttemptsKey)
	if !ok {
		return 0, false
	}
	n, ok := v.(int)
	return n, ok
}

func Mark(c *gin.Context, name string) {
	m := marks(c)
	m[name] = time.Now()
	c.Set(MarksKey, m)
}

func MarkAt(c *gin.Context, name string) time.Time {
	m := marks(c)
	return m[name]
}

func marks(c *gin.Context) map[string]time.Time {
	v, ok := c.Get(MarksKey)
	if ok {
		if m, ok := v.(map[string]time.Time); ok {
			return m
		}
	}
	m := map[string]time.Time{}
	c.Set(MarksKey, m)
	return m
}
