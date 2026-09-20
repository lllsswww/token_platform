package auth

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/httperr"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

type Options struct {
	InternalKey string
	Parents     usage.ParentBook
}

// Middleware fills the Auth slot. It only depends on TokenStore.
// Rate limit / quota / billing stay out of this package.
func Middleware(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return MiddlewareOpts(tokens, touch, Options{})
}

func MiddlewareOpts(tokens tokenstore.Store, touch tokenstore.Toucher, opts Options) gin.HandlerFunc {
	internalKey := strings.TrimSpace(opts.InternalKey)
	return func(c *gin.Context) {
		gwctx.SetGate(c, "auth")
		rid := gwctx.RequestID(c)
		if internalKey != "" && strings.TrimSpace(c.GetHeader("X-Internal-Key")) == internalKey {
			parent := strings.TrimSpace(c.GetHeader("X-Parent-Request-Id"))
			if parent == "" || opts.Parents == nil {
				httperr.TokenInvalid(c, rid)
				return
			}
			rec, ok := opts.Parents.Get(c.Request.Context(), parent)
			if !ok {
				httperr.TokenInvalid(c, rid)
				return
			}
			c.Set(gwctx.TenantIDKey, rec.TenantID)
			c.Set(gwctx.TokenIDKey, rec.TokenID)
			c.Set(gwctx.InternalStepKey, true)
			c.Set(gwctx.ParentRequestIDKey, parent)
			gwctx.Mark(c, "auth")
			c.Next()
			return
		}
		raw := c.GetHeader("Authorization")
		key, ok := bearerKey(raw)
		if !ok || !tokenhash.LooksLikeKey(key) {
			httperr.TokenInvalid(c, rid)
			return
		}
		hash := tokenhash.SumHex(key)
		rec, err := tokens.GetByHash(c.Request.Context(), hash)
		if err != nil {
			if !errors.Is(err, tokenstore.ErrNotFound) {
				log.Printf("token lookup: %v", err)
			}
			httperr.TokenInvalid(c, rid)
			return
		}
		switch {
		case rec.Status == tokenstore.StatusRevoked:
			httperr.TokenRevoked(c, rid)
			return
		case rec.Status == tokenstore.StatusFrozen:
			httperr.TokenFrozen(c, rid)
			return
		case rec.ExpireAt != nil && !rec.ExpireAt.IsZero() && !time.Now().Before(*rec.ExpireAt):
			httperr.TokenExpired(c, rid)
			return
		case rec.TenantStatus == tokenstore.TenantDisabled:
			httperr.TenantInactive(c, rid)
			return
		case rec.Status != tokenstore.StatusActive:
			httperr.TokenInvalid(c, rid)
			return
		}

		c.Set(gwctx.TenantIDKey, rec.TenantID)
		c.Set(gwctx.TokenIDKey, rec.TokenID)
		c.Set(gwctx.TokenPrefixKey, tokenhash.PrefixOf(key))
		gwctx.Mark(c, "auth")
		if opts.Parents != nil && rid != "" {
			_ = opts.Parents.Put(c.Request.Context(), rid, usage.ParentRec{TenantID: rec.TenantID, TokenID: rec.TokenID})
		}
		if touch != nil && rec.TokenID > 0 {
			id := rec.TokenID
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				if err := touch.TouchLastUsed(ctx, id); err != nil {
					log.Printf("token last_used_at: %v", err)
				}
			}()
		}
		c.Next()
	}
}

func bearerKey(header string) (string, bool) {
	if header == "" {
		return "", false
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	key := strings.TrimSpace(header[len(prefix):])
	if key == "" {
		return "", false
	}
	return key, true
}
