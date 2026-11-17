package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"token_system/internal/auth"

	"github.com/gin-gonic/gin"
)

const (
	defaultReauthTTL = 5 * time.Minute
	reasonMaxRunes   = 255
	reasonPeekBytes  = 64 << 10
	// defaultReasonMin is the shortest reason (in characters) high-risk routes accept.
	defaultReasonMin = 4
)

func (s *Server) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

func (s *Server) reauthTTL() time.Duration {
	if s.ReauthTTL > 0 {
		return s.ReauthTTL
	}
	return defaultReauthTTL
}

type reauthBody struct {
	Password string `json:"password"`
}

// reauth is POST /auth/reauth. The caller proves they still know their password;
// the session then counts as freshly verified for ReauthTTL.
// Failures return 403 (never 401, which the browser treats as "session over").
func (s *Server) reauth(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	c.Set(ctxAuditTargetID, strconv.FormatInt(ident.User.ID, 10))
	rs, ok := s.Sessions.(auth.ReauthStore)
	if !ok || s.Auth == nil {
		failCode(c, http.StatusServiceUnavailable, "二次验证暂不可用", "REAUTH_UNAVAILABLE")
		return
	}
	sid, err := c.Cookie(sessionCookie)
	if err != nil || strings.TrimSpace(sid) == "" {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if strings.EqualFold(ident.IdP, "oidc") {
		// An OIDC account has no password here; the generic "wrong password"
		// would send the operator in circles.
		failCode(c, http.StatusForbidden, "此账号通过企业单点登录（SSO）登录，没有本地密码，无法在平台内二次验证。请联系管理员为你开通本地账号，或由有本地账号的管理员执行此操作", "REAUTH_SSO_ONLY")
		return
	}
	var in reauthBody
	if err := c.ShouldBindJSON(&in); err != nil || in.Password == "" {
		fail(c, http.StatusBadRequest, "请输入当前登录密码")
		return
	}
	gateKey := "reauth:" + strconv.FormatInt(ident.User.ID, 10)
	gate := s.loginAttempts()
	if gate.blocked(c.Request.Context(), gateKey) {
		failCode(c, http.StatusTooManyRequests, "密码错误次数过多，请稍后再试", "LOGIN_LOCKED")
		return
	}
	p, err := s.Auth.Authenticate(c.Request.Context(), ident.User.Name, in.Password)
	if err != nil || p.UserID != ident.User.ID {
		if gate.fail(c.Request.Context(), gateKey) {
			failCode(c, http.StatusTooManyRequests, "密码错误次数过多，请稍后再试", "LOGIN_LOCKED")
			return
		}
		failCode(c, http.StatusForbidden, "密码不正确", "REAUTH_INVALID_PASSWORD")
		return
	}
	gate.reset(c.Request.Context(), gateKey)
	at := s.now()
	if err := rs.MarkReauth(c.Request.Context(), sid, at); err != nil {
		if err == auth.ErrNoSession {
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ttl := s.reauthTTL()
	c.JSON(http.StatusOK, gin.H{
		"ok":           true,
		"ttl_sec":      int(ttl.Seconds()),
		"reauth_until": at.Add(ttl).UTC().Format(time.RFC3339),
	})
}

// requireReauth guards a high-risk write route: the session must have passed
// POST /auth/reauth within ttl (<= 0 means the configured ReauthTTL). It does
// nothing unless REAUTH_ENFORCE is on, so deploying it changes no behaviour.
// A rejected call is not written to the audit table: the action never ran.
func (s *Server) requireReauth(ttl time.Duration) gin.HandlerFunc {
	return s.reauthGuard(ttl, false)
}

// requireReauthAlways is requireReauth without the on/off switch. It guards the
// switch itself, so it can be changed even while enforcement is off.
func (s *Server) requireReauthAlways(ttl time.Duration) gin.HandlerFunc {
	return s.reauthGuard(ttl, true)
}

func (s *Server) reauthGuard(ttl time.Duration, always bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !always && !s.reauthEnforced() {
			c.Next()
			return
		}
		limit := ttl
		if limit <= 0 {
			limit = s.reauthTTL()
		}
		if s.recentReauth(c, limit) {
			c.Next()
			return
		}
		c.Set(ctxAuditSkip, true)
		abortCode(c, http.StatusForbidden, "此操作需要重新输入登录密码确认身份", "REAUTH_REQUIRED")
	}
}

func (s *Server) recentReauth(c *gin.Context, limit time.Duration) bool {
	rs, ok := s.Sessions.(auth.ReauthStore)
	if !ok {
		return false
	}
	sid, err := c.Cookie(sessionCookie)
	if err != nil || strings.TrimSpace(sid) == "" {
		return false
	}
	at, err := rs.LastReauth(c.Request.Context(), sid)
	if err != nil || at.IsZero() {
		return false
	}
	return s.now().Sub(at) <= limit
}

// requireReason asks for a written reason on a high-risk write route, from the
// X-Audit-Reason header (percent-encoded UTF-8 is accepted) or the "reason"
// field of a JSON body. The reason is always recorded in the audit row when
// present; it is only mandatory when REAUTH_ENFORCE is on.
func (s *Server) requireReason(minLen int) gin.HandlerFunc {
	return s.reasonGuard(minLen, false)
}

func (s *Server) requireReasonAlways(minLen int) gin.HandlerFunc {
	return s.reasonGuard(minLen, true)
}

func (s *Server) reasonGuard(minLen int, always bool) gin.HandlerFunc {
	if minLen <= 0 {
		minLen = defaultReasonMin
	}
	return func(c *gin.Context) {
		reason := requestReason(c)
		if reason != "" {
			c.Set(ctxAuditReason, reason)
		}
		if (always || s.reauthEnforced()) && utf8.RuneCountInString(reason) < minLen {
			abortCode(c, http.StatusBadRequest, fmt.Sprintf("请填写操作原因（至少 %d 个字）", minLen), "REASON_REQUIRED")
			return
		}
		c.Next()
	}
}

func cleanReason(raw string) string {
	raw = strings.TrimSpace(raw)
	if utf8.RuneCountInString(raw) > reasonMaxRunes {
		raw = string([]rune(raw)[:reasonMaxRunes])
	}
	return raw
}

func headerReason(c *gin.Context) string {
	raw := strings.TrimSpace(c.GetHeader("X-Audit-Reason"))
	if raw == "" {
		return ""
	}
	if dec, err := url.PathUnescape(raw); err == nil {
		raw = dec
	}
	return cleanReason(raw)
}

// requestReason reads the reason without consuming the request body.
func requestReason(c *gin.Context) string {
	if r := headerReason(c); r != "" {
		return r
	}
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return ""
	}
	if !strings.Contains(strings.ToLower(c.GetHeader("Content-Type")), "json") {
		return ""
	}
	orig := c.Request.Body
	peek, _ := io.ReadAll(io.LimitReader(orig, reasonPeekBytes))
	c.Request.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(peek), orig), orig}
	var doc struct {
		Reason any `json:"reason"`
	}
	if err := json.Unmarshal(peek, &doc); err != nil {
		return ""
	}
	if s, ok := doc.Reason.(string); ok {
		return cleanReason(s)
	}
	return ""
}

// auditReason is the reason stored on the audit row.
func auditReason(c *gin.Context) string {
	if r := auditCtxString(c, ctxAuditReason); r != "" {
		return r
	}
	return headerReason(c)
}
