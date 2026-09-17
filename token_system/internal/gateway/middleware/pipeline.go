package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"token_system/internal/admission"
	"token_system/internal/billing"
	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/httperr"
	"token_system/internal/routing"
	"token_system/internal/tokenstore"

	"github.com/redis/go-redis/v9"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Chain order is fixed for later stages:
// RequestID → Auth → RateLimit → Quota → Validate → Route → Freeze → Forward
// Empty slots are no-ops. Do not fold auth/billing into Forward.

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := uuid.NewString()
		c.Set(gwctx.RequestIDKey, id)
		c.Set(gwctx.StartAtKey, time.Now())
		c.Header("X-Request-Id", id)
		c.Next()
	}
}

func Auth(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return auth.Middleware(tokens, touch)
}

func AuthOpts(tokens tokenstore.Store, touch tokenstore.Toucher, opts auth.Options) gin.HandlerFunc {
	return auth.MiddlewareOpts(tokens, touch, opts)
}

func RateLimit(h *holder.Holder, stack *admission.Stack) gin.HandlerFunc {
	if stack == nil {
		return passthrough
	}
	return func(c *gin.Context) {
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		dims := admission.Dims{
			TenantID: gwctx.TenantID(c),
			TokenID:  gwctx.TokenID(c),
			Tokens:   estimateTokens(raw, stack.TPMFallback),
		}
		d, err := stack.AllowRate(c.Request.Context(), h.Get(), dims)
		if err != nil {
			httperr.RateLimited(c, rid, 1)
			return
		}
		if !d.Allow {
			httperr.RateLimited(c, rid, d.RetryAfter)
			return
		}
		c.Set(gwctx.EstimatedTokensKey, dims.Tokens)
		c.Set(gwctx.RateWindowKey, admission.WindowMinute(time.Now()))
		if len(d.AcquiredConcurrency) > 0 {
			keys := d.AcquiredConcurrency
			defer stack.ReleaseConcurrency(context.Background(), keys)
		}
		c.Next()
	}
}

func Quota(h *holder.Holder, stack *admission.Stack) gin.HandlerFunc {
	if stack == nil {
		return passthrough
	}
	return func(c *gin.Context) {
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		dims := admission.Dims{
			TenantID: gwctx.TenantID(c),
			TokenID:  gwctx.TokenID(c),
		}
		res, d, err := stack.ReserveQuota(c.Request.Context(), h.Get(), dims)
		if err != nil {
			httperr.QuotaExceeded(c, rid)
			return
		}
		if !d.Allow {
			if d.RedisUnavailable {
				httperr.RateLimited(c, rid, d.RetryAfter)
				return
			}
			httperr.QuotaExceeded(c, rid)
			return
		}
		c.Next()
		if len(res.Keys) > 0 && c.Writer.Status() >= 400 {
			_ = stack.RefundQuota(context.Background(), res)
		}
	}
}

func Freeze(rpc billing.RPC, rdb *redis.Client, ttl, beat time.Duration) gin.HandlerFunc {
	if rpc == nil {
		return passthrough
	}
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	if beat <= 0 {
		beat = 15 * time.Second
	}
	return func(c *gin.Context) {
		if gwctx.InternalStep(c) {
			c.Next()
			return
		}
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		prompt, completion := estimateFreezeTokens(raw)
		if fallback := gwctx.EstimatedTokens(c); completion == 0 && fallback > 0 {
			completion = fallback
		}
		reply, err := rpc.Freeze(c.Request.Context(), billing.FreezeReq{
			TenantID:         gwctx.TenantID(c),
			RequestID:        rid,
			Model:            gwctx.PublicModel(c),
			PromptTokens:     prompt,
			CompletionTokens: completion,
			TTLSeconds:       int64(ttl / time.Second),
		})
		if err != nil {
			switch {
			case errors.Is(err, billing.ErrInsufficientBalance):
				httperr.InsufficientBalance(c, rid)
			case errors.Is(err, billing.ErrPriceUnavailable):
				httperr.PriceUnavailable(c, rid)
			default:
				httperr.BillingUnavailable(c, rid)
			}
			return
		}
		c.Set(gwctx.HoldIDKey, reply.HoldID)
		stop := startHoldHeartbeat(c.Request.Context(), rdb, reply.HoldID, beat)
		defer stop()
		c.Next()
		if c.Writer.Status() >= 400 && reply.HoldID != "" {
			_, _ = rpc.Release(context.Background(), billing.ReleaseReq{RequestID: rid, Reason: "forward_failed"})
		}
	}
}

func passthrough(c *gin.Context) {
	c.Next()
}

type chatRequest struct {
	Model     string `json:"model"`
	MaxTokens int64  `json:"max_tokens"`
}

func peekBody(c *gin.Context) []byte {
	if raw := gwctx.RawBody(c); len(raw) > 0 {
		return raw
	}
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil
	}
	_ = c.Request.Body.Close()
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	c.Set(gwctx.RawBodyKey, raw)
	return raw
}

func estimateFreezeTokens(raw []byte) (prompt, completion int64) {
	if len(raw) == 0 {
		return 64, 256
	}
	var req struct {
		Model     string `json:"model"`
		MaxTokens int64  `json:"max_tokens"`
		Messages  []any  `json:"messages"`
		Prompt    any    `json:"prompt"`
	}
	_ = json.Unmarshal(raw, &req)
	if req.MaxTokens > 0 {
		completion = req.MaxTokens
	} else {
		completion = 256
	}
	approx := int64(len(raw) / 4)
	if approx < 1 {
		approx = 1
	}
	if approx > 8000 {
		approx = 8000
	}
	prompt = approx
	if len(req.Messages) == 0 && req.Prompt == nil {
		prompt = 64
	}
	return prompt, completion
}

func startHoldHeartbeat(ctx context.Context, rdb *redis.Client, holdID string, every time.Duration) func() {
	if rdb == nil || holdID == "" {
		return func() {}
	}
	if every <= 0 {
		every = 15 * time.Second
	}
	done := make(chan struct{})
	write := func() {
		_ = rdb.Set(context.Background(), billing.HeartbeatKey(holdID), "1", every*3).Err()
	}
	write()
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				write()
			}
		}
	}()
	return func() { close(done) }
}

func estimateTokens(raw []byte, fallback int64) int64 {
	if fallback <= 0 {
		fallback = 256
	}
	if len(raw) == 0 {
		return fallback
	}
	var req chatRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return fallback
	}
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return fallback
}

func Validate(h *holder.Holder) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := peekBody(c)
		if raw == nil && c.Request.Body != nil {
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		var req chatRequest
		_ = json.Unmarshal(raw, &req)
		list := h.Get().Enabled(req.Model)
		if len(list) == 0 {
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		c.Set(gwctx.PublicModelKey, req.Model)
		if !gwctx.InternalStep(c) {
			if tenantID := gwctx.TenantID(c); tenantID > 0 {
				if allowed := h.Get().ModelsOf(tenantID); len(allowed) > 0 {
					ok := false
					for _, m := range allowed {
						if m == req.Model {
							ok = true
							break
						}
					}
					if !ok {
						httperr.ModelNotAuthorized(c, gwctx.RequestID(c))
						return
					}
				}
			}
		}
		c.Next()
	}
}

func Route(h *holder.Holder, picker routepicker.Picker) gin.HandlerFunc {
	return func(c *gin.Context) {
		target, err := picker.Pick(c.Request.Context(), h.Get(), gwctx.PublicModel(c))
		if err != nil {
			if routing.IsNoHealthy(err) {
				httperr.ServiceUnavailable(c, gwctx.RequestID(c))
				return
			}
			// Mapping absence is Validate's job (404). Do not emit 503 here.
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		c.Set(gwctx.TargetKey, target)
		c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
		c.Next()
		if obs, ok := picker.(routepicker.Observer); ok {
			obs.Observe(context.Background(), target, c.Writer.Status())
		}
	}
}

func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id, X-Parent-Request-Id, X-Internal-Key, X-Tenant-Id")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel, Retry-After")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
