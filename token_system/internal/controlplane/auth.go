package controlplane

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

const sessionCookie = "cp_sid"
const landCookie = "cp_land"

type loginBody struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Phone    string `json:"phone"`
	Code     string `json:"code"`
	Method   string `json:"method"`
	Entry    string `json:"entry"`
}

func (s *Server) asSSO() auth.SSO {
	sso, ok := s.Auth.(auth.SSO)
	if !ok {
		return nil
	}
	return sso
}

func (s *Server) publicOrigin(c *gin.Context) string {
	if strings.TrimSpace(s.PublicBase) != "" {
		return strings.TrimRight(s.PublicBase, "/")
	}
	host := c.Request.Host
	if host == "" {
		return "http://127.0.0.1:8081"
	}
	scheme := "http"
	if c.Request.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + host
}

// logoutOrigin is where the browser returns after a federated logout: the host
// it signed out on when that is the portal or the console, otherwise PublicBase.
func (s *Server) logoutOrigin(c *gin.Context) string {
	if origin, ok := s.hostOrigin(c); ok {
		return origin
	}
	return s.publicOrigin(c)
}

func (s *Server) authMethods(c *gin.Context) {
	out := auth.Methods{LocalEnabled: true, Items: []auth.IdPPublic{}}
	if sso := s.asSSO(); sso != nil {
		m, err := sso.Methods(c.Request.Context())
		if err != nil {
			fail(c, http.StatusInternalServerError, "auth methods unavailable")
			return
		}
		out = m
	}
	if v := strings.TrimSpace(s.AgreementVersion); v != "" {
		out.Agreement = &auth.Agreement{Version: v, URL: strings.TrimSpace(s.AgreementURL)}
	}
	out.Items = filterIdPEntry(out.Items, c.Query("entry"))
	c.JSON(http.StatusOK, out)
}

func filterIdPEntry(items []auth.IdPPublic, entry string) []auth.IdPPublic {
	entry = strings.ToLower(strings.TrimSpace(entry))
	if entry == "" {
		return items
	}
	out := make([]auth.IdPPublic, 0, len(items))
	for _, it := range items {
		switch entry {
		case "console":
			if it.TenantID > 0 || strings.TrimSpace(it.DefaultRole) == "" || auth.IsPortalRole(it.DefaultRole) {
				continue
			}
		case "portal":
			if it.TenantID > 0 || auth.ConsoleStaffRole(it.DefaultRole) {
				continue
			}
		case "join":
			if it.TenantID <= 0 {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (s *Server) ssoStart(c *gin.Context) {
	failTo := auth.SanitizeLoginFail(c.Query("fail"))
	fail := func() {
		c.Redirect(http.StatusFound, auth.WithLoginError(failTo, "sso"))
	}
	sso := s.asSSO()
	if sso == nil {
		fail()
		return
	}
	idpID, _ := strconv.ParseInt(strings.TrimSpace(c.Query("idp_id")), 10, 64)
	if idpID <= 0 {
		fail()
		return
	}
	url, err := sso.StartSSO(c.Request.Context(), idpID, c.Query("redirect"), failTo)
	if err != nil {
		log.Printf("sso start: %v", err)
		fail()
		return
	}
	c.Redirect(http.StatusFound, url)
}

func (s *Server) ssoCallback(c *gin.Context) {
	sso := s.asSSO()
	if sso == nil {
		c.Redirect(http.StatusFound, auth.WithLoginError("/login", "sso"))
		return
	}
	_ = c.Request.ParseForm()
	in := auth.CallbackInput{
		Code:  firstForm(c, "code"),
		State: firstForm(c, "state"),
		Raw:   c.Request.Form,
	}
	p, returnTo, failTo, err := sso.HandleCallback(c.Request.Context(), in)
	if err != nil {
		log.Printf("sso callback: %v", err)
		logEntry := ""
		if strings.TrimSpace(failTo) != "" {
			logEntry = entryFromLoginFail(failTo)
		}
		s.appendLoginLog(c, store.LoginLogRow{Entry: logEntry, Method: "sso", Result: "fail", Reason: "sso"})
		c.Redirect(http.StatusFound, auth.WithLoginError(failTo, "sso"))
		return
	}
	ssoEntry := entryFromLoginFail(failTo)
	ssoFail := func(reason string) {
		s.appendLoginLog(c, store.LoginLogRow{UserID: p.UserID, Entry: ssoEntry, Method: "sso", Result: "fail", Reason: reason})
	}
	ident, err := s.Auth.CurrentUser(c.Request.Context(), p.UserID)
	if err != nil {
		if errors.Is(err, auth.ErrMemberPending) {
			ssoFail("MEMBER_PENDING")
			c.Redirect(http.StatusFound, "/portal/login?view=employee&error=member_pending")
			return
		}
		if errors.Is(err, auth.ErrAccountDisabled) {
			ssoFail("ACCOUNT_DISABLED")
			c.Redirect(http.StatusFound, "/portal/login?error=account_disabled")
			return
		}
		ssoFail("sso")
		c.Redirect(http.StatusFound, auth.WithLoginError(failTo, "sso"))
		return
	}
	if !s.entryAllowedForHost(c, ssoEntry) || !auth.AllowsEntry(ssoEntry, ident) {
		ssoFail("WRONG_ENTRY")
		c.Redirect(http.StatusFound, auth.WithLoginError(failTo, "wrong_entry"))
		return
	}
	sid, err := s.Sessions.Create(c.Request.Context(), p.UserID)
	if err != nil {
		ssoFail("session")
		c.Redirect(http.StatusFound, auth.WithLoginError(failTo, "sso"))
		return
	}
	s.appendLoginLog(c, store.LoginLogRow{UserID: p.UserID, Entry: ssoEntry, Method: "sso", Result: "ok"})
	s.setSessionCookie(c, sid, int(s.Sessions.TTL().Seconds()))
	s.setLandCookie(c)
	if returnTo == "" {
		returnTo = "/home"
	}
	c.Redirect(http.StatusFound, returnTo)
}

func firstForm(c *gin.Context, key string) string {
	if v := strings.TrimSpace(c.Query(key)); v != "" {
		return v
	}
	return strings.TrimSpace(c.PostForm(key))
}

func (s *Server) login(c *gin.Context) {
	var in loginBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	method := strings.ToLower(strings.TrimSpace(in.Method))
	// Every outcome below, success or not, ends in one login record.
	logMethod, logName := "password", strings.TrimSpace(in.Name)
	if method == "sms" {
		logMethod = "sms"
	}
	if logName == "" {
		logName = strings.TrimSpace(in.Phone)
	}
	defer func() {
		s.recordLogin(c, strings.ToLower(strings.TrimSpace(in.Entry)), logMethod, logName)
	}()
	// The host check runs before any credential is looked at, so a platform
	// password typed into the portal never reaches the account check.
	if entry := strings.ToLower(strings.TrimSpace(in.Entry)); (entry == "console" || entry == "portal") && !s.entryAllowedForHost(c, entry) {
		failCode(c, http.StatusForbidden, "wrong entry", "WRONG_ENTRY")
		return
	}
	var userID int64
	var loginKey string
	if method == "sms" {
		id, ok := s.loginBySMS(c, in)
		if !ok {
			return
		}
		userID = id
		c.Set(ctxLoginUser, id)
	} else {
		name := strings.TrimSpace(in.Name)
		if name == "" && strings.TrimSpace(in.Phone) != "" {
			phone, err := auth.NormalizePhone(in.Phone)
			if err != nil {
				fail(c, http.StatusUnauthorized, "invalid credentials")
				return
			}
			name = phone
		}
		loginKey = passwordLoginKey(name)
		if loginKey != "" && s.loginAttempts().blocked(c.Request.Context(), loginKey) {
			failCode(c, http.StatusTooManyRequests, "too many login attempts", "LOGIN_LOCKED")
			return
		}
		p, err := s.Auth.Authenticate(c.Request.Context(), name, in.Password)
		if err != nil {
			if loginKey != "" && s.loginAttempts().fail(c.Request.Context(), loginKey) {
				failCode(c, http.StatusTooManyRequests, "too many login attempts", "LOGIN_LOCKED")
				return
			}
			fail(c, http.StatusUnauthorized, "invalid credentials")
			return
		}
		userID = p.UserID
		c.Set(ctxLoginUser, p.UserID)
	}
	ident, err := s.Auth.CurrentUser(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, auth.ErrMemberPending) {
			failCode(c, http.StatusForbidden, "member pending", "MEMBER_PENDING")
			return
		}
		if errors.Is(err, auth.ErrAccountDisabled) {
			failCode(c, http.StatusForbidden, "account disabled", "ACCOUNT_DISABLED")
			return
		}
		fail(c, http.StatusUnauthorized, "invalid credentials")
		return
	}
	c.Set(ctxLoginIdP, ident.IdP)
	entry := strings.ToLower(strings.TrimSpace(in.Entry))
	if entry != "console" && entry != "portal" {
		fail(c, http.StatusBadRequest, "invalid entry")
		return
	}
	if !auth.AllowsEntry(entry, ident) {
		failCode(c, http.StatusForbidden, "wrong entry", "WRONG_ENTRY")
		return
	}
	sid, err := s.Sessions.Create(c.Request.Context(), userID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "session failed")
		return
	}
	s.setSessionCookie(c, sid, int(s.Sessions.TTL().Seconds()))
	if loginKey != "" {
		s.loginAttempts().reset(c.Request.Context(), loginKey)
	}
	ident.RequireVerifiedEmail = s.RequireVerifiedEmail
	c.JSON(http.StatusOK, ident)
}

func (s *Server) logout(c *gin.Context) {
	var userID int64
	if sid, err := c.Cookie(sessionCookie); err == nil && sid != "" {
		userID, _ = s.Sessions.Get(c.Request.Context(), sid)
		_ = s.Sessions.Delete(c.Request.Context(), sid)
	}
	s.clearSessionCookie(c)
	if userID > 0 {
		if sso := s.asSSO(); sso != nil {
			dest := s.logoutOrigin(c) + s.loginLandingPath(c)
			if url, err := sso.LogoutURL(c.Request.Context(), userID, dest); err == nil && url != "" {
				c.JSON(http.StatusOK, gin.H{"idp_logout_url": url})
				return
			}
		}
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) me(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	ident.RequireVerifiedEmail = s.RequireVerifiedEmail
	c.JSON(http.StatusOK, ident)
}

type passwordChangeBody struct {
	Current string `json:"current_password"`
	Next    string `json:"new_password"`
}

func (s *Server) changePassword(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "password change unavailable", "PASSWORD_CHANGE_UNAVAILABLE")
		return
	}
	var in passwordChangeBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := auth.CheckPassword(in.Next); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if in.Next == in.Current {
		fail(c, http.StatusBadRequest, "new password must differ")
		return
	}
	user, err := s.Store.GetAdminUser(ident.User.ID)
	if err != nil {
		fail(c, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if !auth.VerifyPassword(user.PasswordHash, in.Current) {
		fail(c, http.StatusUnauthorized, "invalid credentials")
		return
	}
	hash, err := auth.HashPassword(in.Next)
	if err != nil {
		fail(c, http.StatusInternalServerError, "password change failed")
		return
	}
	must := user.MustChangePassword
	if must && s.Sessions != nil {
		if err := s.Sessions.DeleteByUser(c.Request.Context(), ident.User.ID); err != nil {
			fail(c, http.StatusInternalServerError, "password change failed")
			return
		}
	}
	if err := s.Store.SetPassword(ident.User.ID, hash, false); err != nil {
		fail(c, http.StatusInternalServerError, "password change failed")
		return
	}
	if hashes, err := s.Store.ListTokenHashesByUser(ident.User.ID); err == nil && s.Tokens != nil {
		s.Tokens.DropMany(c.Request.Context(), hashes)
	}
	_ = s.Store.AppendAudit(store.AuditRow{
		ActorUserID: ident.User.ID,
		Action:      "auth.password",
		TargetType:  "user",
		TargetID:    strconv.FormatInt(ident.User.ID, 10),
		Result:      "ok",
	})
	if must {
		s.clearSessionCookie(c)
		c.JSON(http.StatusOK, gin.H{"logged_out": true})
		return
	}
	next, err := s.Auth.CurrentUser(c.Request.Context(), ident.User.ID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "password change failed")
		return
	}
	next.RequireVerifiedEmail = s.RequireVerifiedEmail
	c.JSON(http.StatusOK, next)
}

func entryFromLoginFail(failTo string) string {
	if strings.HasPrefix(strings.TrimSpace(failTo), "/portal") {
		return "portal"
	}
	return "console"
}

func (s *Server) setSessionCookie(c *gin.Context, sid string, maxAge int) {
	if maxAge <= 0 {
		maxAge = 12 * 3600
	}
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookie, sid, maxAge, "/", "", s.cookieSecure(c), true)
}

// setLandCookie lets the next full page load restore a session that was just
// created by a browser redirect. Password login stays inside the page and does
// not set it, so a refresh cannot keep that session.
func (s *Server) setLandCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(landCookie, "1", 120, "/", "", s.cookieSecure(c), false)
}

func (s *Server) clearSessionCookie(c *gin.Context) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(sessionCookie, "", -1, "/", "", s.cookieSecure(c), true)
}

func hasRole(ident auth.Identity, code string) bool {
	for _, role := range ident.Roles {
		if role == code {
			return true
		}
	}
	return false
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
			s.clearSessionCookie(c)
			if errors.Is(err, auth.ErrMemberPending) {
				abortCode(c, http.StatusForbidden, "member pending", "MEMBER_PENDING")
				return
			}
			if errors.Is(err, auth.ErrAccountDisabled) {
				abortCode(c, http.StatusForbidden, "account disabled", "ACCOUNT_DISABLED")
				return
			}
			abortJSON(c, http.StatusUnauthorized, "unauthorized")
			return
		}
		c.Set(ctxIdentity, ident)
		c.Next()
	}
}

func (s *Server) blockUntilPasswordChanged() gin.HandlerFunc {
	return func(c *gin.Context) {
		ident, ok := identityFrom(c)
		if !ok || !ident.MustChangePassword || passwordChangeAllowed(c) {
			c.Next()
			return
		}
		abortCode(c, http.StatusForbidden, "password change required", "PASSWORD_CHANGE_REQUIRED")
	}
}

func passwordChangeAllowed(c *gin.Context) bool {
	path := c.Request.URL.Path
	switch {
	case c.Request.Method == http.MethodGet && path == "/api/v1/auth/me":
		return true
	case c.Request.Method == http.MethodPost && path == "/api/v1/auth/password":
		return true
	default:
		return false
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

const ctxIdentity = "cpIdentity"

func (s *Server) requireTenantAudience() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, scoped := s.scopeTenantID(c); !scoped {
			abortJSON(c, http.StatusForbidden, "tenant session required")
			return
		}
		c.Next()
	}
}

func (s *Server) requirePlatformAudience() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, scoped := s.scopeTenantID(c); scoped {
			abortJSON(c, http.StatusForbidden, "platform session required")
			return
		}
		c.Next()
	}
}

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

func (s *Server) tenantScoped(c *gin.Context) bool {
	_, ok := s.scopeTenantID(c)
	return ok
}
