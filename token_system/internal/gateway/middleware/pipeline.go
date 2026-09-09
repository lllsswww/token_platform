package middleware

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/httperr"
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
		c.Header("X-Request-Id", id)
		c.Next()
	}
}

func Auth(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return auth.Middleware(tokens, touch)
}

func RateLimit() gin.HandlerFunc {
	return passthrough
}

func Quota() gin.HandlerFunc {
	return passthrough
}

func Freeze() gin.HandlerFunc {
	return passthrough
}

func passthrough(c *gin.Context) {
	c.Next()
}

type chatRequest struct {
	Model string `json:"model"`
}

func Validate(h *holder.Holder) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw, err := io.ReadAll(c.Request.Body)
		if err != nil {
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		_ = c.Request.Body.Close()
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
		c.Set(gwctx.RawBodyKey, raw)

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
		target, err := picker.Pick(h.Get(), gwctx.PublicModel(c))
		if err != nil {
			// Mapping absence is Validate's job (404). Do not emit 503 here.
			httperr.ModelNotFound(c, gwctx.RequestID(c))
			return
		}
		c.Set(gwctx.TargetKey, target)
		c.Header("X-Target-Channel", strconv.FormatInt(target.ChannelID, 10))
		c.Next()
	}
}

func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
