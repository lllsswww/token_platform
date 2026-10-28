package auth

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/httperr"
	"token_system/internal/tokenhash"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

// IPBlacklist is the global IP deny list (exact IP or CIDR). Checked after client IP
// is resolved and before the per-key CIDR allowlist (先黑后白).
type IPBlacklist interface {
	Blocked(ctx context.Context, ip string) bool
}

type Options struct {
	InternalKey    string
	Parents        usage.ParentBook
	Blacklist      tokenstore.BlacklistChecker
	IPBlacklist    IPBlacklist
	ClientIPSource string
	DenyPending    bool
}

// Middleware fills the Auth slot. It only depends on TokenStore.
// Rate limit / quota / billing stay out of this package.
func Middleware(tokens tokenstore.Store, touch tokenstore.Toucher) gin.HandlerFunc {
	return MiddlewareOpts(tokens, touch, Options{})
}

func MiddlewareOpts(tokens tokenstore.Store, touch tokenstore.Toucher, opts Options) gin.HandlerFunc {
	internalKey := strings.TrimSpace(opts.InternalKey)
	ipSource := strings.ToLower(strings.TrimSpace(opts.ClientIPSource))
	if ipSource == "" {
		ipSource = "xff"
	}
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
		prefix := tokenhash.PrefixOf(key)
		if opts.Blacklist != nil {
			hit, err := opts.Blacklist.IsBlacklisted(c.Request.Context(), hash, prefix)
			if err != nil {
				log.Printf("token blacklist: %v", err)
			} else if hit {
				httperr.Blacklisted(c, rid)
				return
			}
		}
		rec, err := tokens.GetByHash(c.Request.Context(), hash)
		if err != nil {
			if !errors.Is(err, tokenstore.ErrNotFound) {
				log.Printf("token lookup: %v", err)
			}
			httperr.TokenInvalid(c, rid)
			return
		}
		if rec.Blacklisted {
			httperr.Blacklisted(c, rid)
			return
		}
		now := time.Now()
		switch {
		case rec.Status == tokenstore.StatusRevoked:
			httperr.TokenRevoked(c, rid)
			return
		case rec.Status == tokenstore.StatusFrozen:
			httperr.TokenFrozen(c, rid)
			return
		case rec.Status == tokenstore.StatusExpired:
			httperr.TokenExpired(c, rid)
			return
		case rec.ExpireAt != nil && !rec.ExpireAt.IsZero() && !now.Before(*rec.ExpireAt):
			httperr.TokenExpired(c, rid)
			return
		case rec.Status == tokenstore.StatusRotating && rec.RotateExpireAt != nil && !rec.RotateExpireAt.IsZero() && !now.Before(*rec.RotateExpireAt):
			httperr.TokenRevoked(c, rid)
			return
		case !tokenstore.TenantAdmitted(rec.TenantStatus):
			msg := "tenant is suspended"
			if rec.TenantReason == "arrears" {
				msg = "tenant is suspended due to unpaid bills"
			}
			httperr.TenantInactiveMsg(c, rid, msg)
			return
		case rec.Status == tokenstore.StatusPending && opts.DenyPending:
			httperr.TokenPendingLimit(c, rid)
			return
		case !tokenstore.StatusCallable(rec.Status):
			httperr.TokenInvalid(c, rid)
			return
		}
		if rec.PasswordPending {
			httperr.PasswordChangeRequired(c, rid)
			return
		}

		ip := clientIP(c, ipSource)
		if opts.IPBlacklist != nil && opts.IPBlacklist.Blocked(c.Request.Context(), ip) {
			httperr.Blacklisted(c, rid)
			return
		}
		if !ipAllowed(ip, rec.CIDRs) {
			httperr.IPNotAllowed(c, rid)
			return
		}

		c.Set(gwctx.TenantIDKey, rec.TenantID)
		c.Set(gwctx.TokenIDKey, rec.TokenID)
		c.Set(gwctx.UserIDKey, rec.UserID)
		c.Set(gwctx.TokenPrefixKey, prefix)
		c.Set(gwctx.TokenPendingKey, rec.Status == tokenstore.StatusPending)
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

func clientIP(c *gin.Context, source string) string {
	if source == "remote" {
		return remoteIP(c)
	}
	xff := strings.TrimSpace(c.GetHeader("X-Forwarded-For"))
	if xff != "" {
		left := strings.TrimSpace(strings.Split(xff, ",")[0])
		if left != "" {
			return left
		}
	}
	return remoteIP(c)
}

func remoteIP(c *gin.Context) string {
	host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return c.Request.RemoteAddr
}

func ipAllowed(ip string, cidrs []string) bool {
	if len(cidrs) == 0 {
		return true
	}
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, raw := range cidrs {
		if cidrContains(parsed, raw) {
			return true
		}
	}
	return false
}

func cidrContains(ip net.IP, raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if !strings.Contains(raw, "/") {
		other := net.ParseIP(raw)
		return other != nil && ip.Equal(other)
	}
	_, network, err := net.ParseCIDR(raw)
	if err != nil || network == nil {
		return false
	}
	return network.Contains(ip)
}

func ParseCIDRs(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			ip := net.ParseIP(item)
			if ip == nil {
				return nil, errors.New("invalid cidr: " + item)
			}
			if ip.To4() != nil {
				item += "/32"
			} else {
				item += "/128"
			}
		}
		if _, _, err := net.ParseCIDR(item); err != nil {
			return nil, errors.New("invalid cidr: " + item)
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out, nil
}
