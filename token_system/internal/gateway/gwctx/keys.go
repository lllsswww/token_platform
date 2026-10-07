package gwctx

import (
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
)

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
