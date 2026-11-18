package controlplane

import (
	"net/http"
	"net/url"
	"strings"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
)

// DefaultAllowedOrigins are the local development origins (Vite on 5173). They
// apply only when Server.AllowedOrigins is nil; set CP_ALLOWED_ORIGINS in
// production to list the real front-end origins.
var DefaultAllowedOrigins = []string{"http://127.0.0.1:5173", "http://localhost:5173"}

// ParseAllowedOrigins turns the CP_ALLOWED_ORIGINS value (comma separated) into
// normalised origins (scheme://host[:port], lower case, no trailing slash).
// Entries that are not an absolute http(s) origin are dropped. The result is
// never nil, so an empty value means "no cross-origin caller" rather than the
// development defaults.
func ParseAllowedOrigins(raw string) []string {
	out := []string{}
	for _, part := range strings.Split(raw, ",") {
		if o := normalizeOrigin(part); o != "" {
			out = append(out, o)
		}
	}
	return out
}

func normalizeOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return scheme + "://" + strings.ToLower(u.Host)
}

func (s *Server) allowedOrigins() []string {
	if s.AllowedOrigins == nil {
		return DefaultAllowedOrigins
	}
	return s.AllowedOrigins
}

// listedOrigin reports whether origin is configured for cross-origin use: the
// CP_ALLOWED_ORIGINS list or the origin of PublicBase.
func (s *Server) listedOrigin(origin string) bool {
	origin = normalizeOrigin(origin)
	if origin == "" {
		return false
	}
	for _, o := range s.allowedOrigins() {
		if o == origin {
			return true
		}
	}
	return origin == normalizeOrigin(s.PublicBase)
}

// trustedOrigin is the check used for write requests: a listed origin, or the
// same origin as the request itself (the SPA served by this process, or the Vite
// dev proxy, which keeps the browser's Host header).
func (s *Server) trustedOrigin(c *gin.Context, origin string) bool {
	if s.listedOrigin(origin) {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(origin))
	if err != nil || u.Host == "" || c.Request.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, c.Request.Host)
}

// corsMiddleware answers cross-origin requests only for listed origins: the
// origin is echoed (never "*") together with credentials. Any other origin gets
// no Access-Control-Allow-Origin header, so the browser blocks the response.
func (s *Server) corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Writer.Header().Add("Vary", "Origin")
		if origin := c.GetHeader("Origin"); origin != "" && s.listedOrigin(origin) {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
		}
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Request-Id, X-Audit-Reason")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Expose-Headers", "X-Request-Id, X-Target-Channel")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// csrfExempt lists write routes that receive requests from other sites by
// design. They authenticate by a signature, a shared token or the IdP state, not
// by the browser session cookie.
var csrfExempt = map[string]bool{
	"/api/v1/auth/sso/callback": true, // IdP redirect or form_post
	"/api/v1/kyc/face/callback": true, // face provider, shared token
	"/api/v1/payments/callback": true, // PSP, signature
}

func csrfExemptPath(path string) bool {
	// /agent/v1 authenticates with a cluster bearer token, not the session
	// cookie, so a browser Origin must not block the agent.
	return csrfExempt[path] || strings.HasPrefix(path, "/api/v1/payments/callback/") || strings.HasPrefix(path, "/agent/v1/")
}

// sameOriginWrites rejects state-changing requests that a browser marks as
// coming from another site. A request with no Origin and no Referer is not from a
// browser page (curl, gateway, server-to-server) and passes.
func (s *Server) sameOriginWrites() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			c.Next()
			return
		}
		if csrfExemptPath(c.Request.URL.Path) {
			c.Next()
			return
		}
		origin := c.GetHeader("Origin")
		if origin == "" {
			ref := c.GetHeader("Referer")
			if ref == "" {
				c.Next()
				return
			}
			u, err := url.Parse(ref)
			if err != nil || u.Host == "" {
				abortCode(c, http.StatusForbidden, "request origin is not allowed", "CSRF_ORIGIN_DENIED")
				return
			}
			origin = u.Scheme + "://" + u.Host
		}
		if !s.trustedOrigin(c, origin) {
			abortCode(c, http.StatusForbidden, "request origin is not allowed", "CSRF_ORIGIN_DENIED")
			return
		}
		c.Next()
	}
}

// cookieSecure decides the Secure attribute of session cookies from the scheme
// of PublicBase (AUTH_PUBLIC_BASE). Without PublicBase it follows the request.
func (s *Server) cookieSecure(c *gin.Context) bool {
	if base := strings.ToLower(strings.TrimSpace(s.PublicBase)); base != "" {
		return strings.HasPrefix(base, "https://")
	}
	return c.Request.TLS != nil
}

// sessionStoreKind names the admin session backend for /healthz.
func (s *Server) sessionStoreKind() string {
	switch s.Sessions.(type) {
	case nil:
		return "none"
	case *auth.RedisStore:
		return "redis"
	case *auth.MemoryStore:
		return "memory"
	default:
		return "unknown"
	}
}
