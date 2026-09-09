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

	"github.com/gin-gonic/gin"
)

// Middleware fills the Auth slot. It only depends on TokenStore.
// Rate limit / quota / billing stay out of this package.
func Middleware(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := gwctx.RequestID(c)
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
