package controlplane

import (
	"errors"
	"net/http"
	"strings"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
)

const sessionCookie = "cp_sid"

type loginBody struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}

func (s *Server) login(c *gin.Context) {
	var in loginBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.Auth.Authenticate(c.Request.Context(), strings.TrimSpace(in.Name), in.Password)
	if err != nil {
		fail(c, http.StatusUnauthorized, "invalid credentials")
		return
	}
	ident, err := s.Auth.CurrentUser(c.Request.Context(), p.UserID)
	if err != nil {
		fail(c, http.StatusUnauthorized, "invalid credentials")
		return
	}
	sid, err := s.Sessions.Create(c.Request.Context(), p.UserID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "session failed")
		return
	}
	setSessionCookie(c, sid, int(s.Sessions.TTL().Seconds()))
	c.JSON(http.StatusOK, ident)
}

func (s *Server) logout(c *gin.Context) {
	if sid, err := c.Cookie(sessionCookie); err == nil && sid != "" {
		_ = s.Sessions.Delete(c.Request.Context(), sid)
	}
	clearSessionCookie(c)
	c.Status(http.StatusNoContent)
}

func (s *Server) me(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	c.JSON(http.StatusOK, ident)
}

func setSessionCookie(c *gin.Context, sid string, maxAge int) {
	if maxAge <= 0 {
		maxAge = 12 * 3600
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookie, sid, maxAge, "/", "", false, true)
}

func clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookie, "", -1, "/", "", false, true)
}

func identityFrom(c *gin.Context) (auth.Identity, bool) {
	v, ok := c.Get(ctxIdentity)
	if !ok {
		return auth.Identity{}, false
	}
	ident, ok := v.(auth.Identity)
	return ident, ok
}

func (s *Server) requireLogin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if s.Auth == nil || s.Sessions == nil {
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		sid, err := c.Cookie(sessionCookie)
		if err != nil || strings.TrimSpace(sid) == "" {
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		userID, err := s.Sessions.Get(c.Request.Context(), sid)
		if err != nil {
			if !errors.Is(err, auth.ErrNoSession) {
				abortJSON(c, http.StatusUnauthorized, "unauthorized")
				return
			}
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		ident, err := s.Auth.CurrentUser(c.Request.Context(), userID)
		if err != nil {
			_ = s.Sessions.Delete(c.Request.Context(), sid)
			clearSessionCookie(c)
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		c.Set(ctxIdentity, ident)
		c.Next()
	}
}

func (s *Server) requireCap(code string) gin.HandlerFunc {
	return s.requireAny(code)
}

func (s *Server) requireAny(codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		ident, ok := identityFrom(c)
		if !ok {
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		for _, code := range codes {
			if ident.Has(code) {
				c.Next()
				return
			}
		}
		abortJSON(c, http.StatusForbidden, "missing capability "+strings.Join(codes, "|"))
	}
}

func abortJSON(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}

const ctxIdentity = "cpIdentity"

func (s *Server) denyIfOutsideScope(c *gin.Context, tenantID int64) bool {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return true
	}
	scopeID, scoped := ident.TenantScoped()
	if !scoped {
		return false
	}
	if tenantID != scopeID {
		abortJSON(c, http.StatusForbidden, "outside data scope")
		return true
	}
	return false
}

func (s *Server) scopeTenantID(c *gin.Context) (int64, bool) {
	ident, ok := identityFrom(c)
	if !ok {
		return 0, false
	}
	return ident.TenantScoped()
}
