package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"

	"token_system/internal/admission"
	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/httperr"
	"token_system/internal/routing"
	"token_system/internal/tokenstore"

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

func RateLimit(h *holder.Holder, stack *admission.Stack) gin.HandlerFunc {
	if stack == nil {
		return passthrough
	}
	return func(c *gin.Context) {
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

func Freeze() gin.HandlerFunc {
	return passthrough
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
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel, Retry-After")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
