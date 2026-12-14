package controlplane

import (
	"log"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// The login record (auth_login_log) is separate from admin_audit. Login, SMS and
// registration have no admin actor and stay outside the business audit. The record is
// view-only: nothing here blocks an address or judges where a login came from.

const (
	ctxLoginUser = "cpLoginUser"
	ctxLoginIdP  = "cpLoginIdP"
)

// appendLoginLog writes one record. A failed write is logged and never changes the
// outcome of the login.
func (s *Server) appendLoginLog(c *gin.Context, row store.LoginLogRow) {
	row.IP = c.ClientIP()
	row.RequestID = requestID(c)
	if row.Result == "" {
		row.Result = "ok"
	}
	if s.loginLogHook != nil {
		s.loginLogHook(row)
		return
	}
	if s.Store == nil {
		return
	}
	if err := s.Store.AppendLoginLog(row); err != nil {
		log.Printf("auth_login_log: %v", err)
	}
}

// recordLogin closes a POST /auth/login call. It reads the result from the response
// that was just written, so every early return is covered by one place.
func (s *Server) recordLogin(c *gin.Context, entry, method, name string) {
	row := store.LoginLogRow{Entry: entry, Method: method, LoginName: name}
	if v, ok := c.Get(ctxLoginUser); ok {
		if id, ok := v.(int64); ok {
			row.UserID = id
		}
	}
	status := c.Writer.Status()
	if status == http.StatusOK {
		row.Result = "ok"
		// LDAP signs in through the password box; the identity says which IdP it was.
		if v, ok := c.Get(ctxLoginIdP); ok && method == "password" {
			if idp, _ := v.(string); strings.EqualFold(idp, "ldap") {
				row.Method = "ldap"
			}
		}
	} else {
		row.Result = "fail"
		row.Reason = loginFailReason(c, status)
		if row.UserID == 0 && s.Store != nil {
			// A wrong password names no account to the login; the typed name may.
			row.UserID = s.Store.ResolveLoginUserID(name)
		}
	}
	s.appendLoginLog(c, row)
}

func loginFailReason(c *gin.Context, status int) string {
	if v, ok := c.Get(ctxErrCode); ok {
		if code, ok := v.(string); ok && code != "" {
			return code
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return "bad_credentials"
	case status >= http.StatusInternalServerError:
		return "error"
	default:
		return "bad_request"
	}
}

func loginLogJSON(rows []store.LoginLogRow, total int, q store.LoginLogQuery) gin.H {
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"id":         r.ID,
			"user_id":    r.UserID,
			"user_name":  r.UserName,
			"login_name": r.LoginName,
			"entry":      r.Entry,
			"method":     r.Method,
			"result":     r.Result,
			"reason":     r.Reason,
			"ip":         r.IP,
			"request_id": r.RequestID,
			"created_at": r.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return gin.H{"items": items, "total": total, "page": q.Page, "page_size": q.PageSize}
}

// myLoginLog is GET /auth/login-log: the caller's own records, newest first. It takes
// no user id, so one account cannot read another's.
func (s *Server) myLoginLog(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "login log unavailable", "LOGIN_LOG_UNAVAILABLE")
		return
	}
	q := store.LoginLogQuery{
		UserID:   ident.User.ID,
		Result:   strings.TrimSpace(c.Query("result")),
		Page:     intQuery(c, "page", 1),
		PageSize: intQuery(c, "page_size", 20),
	}
	rows, total, err := s.Store.ListLoginLog(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, loginLogJSON(rows, total, q))
}

// listLoginLog is GET /iam/login-log for platform staff with the audit read
// capability. It filters by user, entry, result and time.
func (s *Server) listLoginLog(c *gin.Context) {
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "login log unavailable", "LOGIN_LOG_UNAVAILABLE")
		return
	}
	q := store.LoginLogQuery{
		Entry:    strings.ToLower(strings.TrimSpace(c.Query("entry"))),
		Result:   strings.TrimSpace(c.Query("result")),
		Page:     intQuery(c, "page", 1),
		PageSize: intQuery(c, "page_size", 20),
	}
	if raw := strings.TrimSpace(c.Query("user_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			fail(c, http.StatusBadRequest, "invalid user_id")
			return
		}
		q.UserID = id
	}
	var ok bool
	if q.From, q.To, ok = parseCreatedRange(c); !ok {
		return
	}
	rows, total, err := s.Store.ListLoginLog(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, loginLogJSON(rows, total, q))
}
