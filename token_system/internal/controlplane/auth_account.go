package controlplane

import (
	"crypto/rand"
	"errors"
	"io"
	"log"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

const ctxAgreementVersion = "cpAgreementVersion"

// resetLinkTTL is how long an emailed reset code works.
const resetLinkTTL = 30 * time.Minute

// ---- R5: sign-up agreement -------------------------------------------------

// checkAgreement runs before anything is created or any SMS code is spent. With no
// AgreementVersion configured it does nothing, so registration is exactly as before.
func (s *Server) checkAgreement(c *gin.Context, in registerBody) bool {
	version := strings.TrimSpace(s.AgreementVersion)
	if version == "" {
		return true
	}
	if !in.Agree {
		failCode(c, http.StatusBadRequest, "请先阅读并同意用户协议", "AGREEMENT_REQUIRED")
		return false
	}
	if shown := strings.TrimSpace(in.AgreementVersion); shown != "" && shown != version {
		failCode(c, http.StatusConflict, "用户协议已更新，请重新阅读后再提交", "AGREEMENT_CHANGED")
		return false
	}
	c.Set(ctxAgreementVersion, version)
	return true
}

// recordAgreement stores the acceptance once the account exists. A failed write is
// logged: the account is already created and the user must not be left half signed up.
func (s *Server) recordAgreement(c *gin.Context, userID, tenantID int64) {
	v, ok := c.Get(ctxAgreementVersion)
	if !ok || s.Store == nil {
		return
	}
	version, _ := v.(string)
	if version == "" {
		return
	}
	if err := s.Store.RecordAgreement(userID, tenantID, version, c.ClientIP()); err != nil {
		log.Printf("user_agreement: user=%d: %v", userID, err)
	}
}

// ---- A2: forgot password -----------------------------------------------------

// resetEligible says whether a customer may reset this password without an operator:
// a live local account of a customer tenant that has already chosen its own password.
// Platform staff, SSO accounts and accounts still on a temporary password go through an
// administrator instead (C5).
func (s *Server) resetEligible(c *gin.Context, u auth.UserRow) bool {
	if u.Status != "active" || u.IdPID != nil || u.PasswordHash == "" || u.MustChangePassword {
		return false
	}
	if s.DisableLocalRegister || s.Auth == nil {
		return false
	}
	ident, err := s.Auth.CurrentUser(c.Request.Context(), u.ID)
	if err != nil {
		return false
	}
	_, tenant := ident.TenantScoped()
	return tenant
}

type forgotBody struct {
	Email string `json:"email"`
}

// forgotPassword is POST /auth/password/forgot. It always answers {"sent": true} for a
// well-formed address, so the reply does not tell whether the address is registered.
// Only a verified address on an eligible account receives a link.
func (s *Server) forgotPassword(c *gin.Context) {
	var in forgotBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	email, err := normalizeEmail(in.Email)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid email")
		return
	}
	if s.DisableLocalRegister || s.Store == nil || s.Auth == nil || s.Sessions == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	body := gin.H{"sent": true}
	u, err := s.Store.GetAdminUserByEmail(email)
	if err != nil || u.EmailStatus != "verified" || !s.resetEligible(c, u) {
		c.JSON(http.StatusOK, body)
		return
	}
	plain, err := newVerifyToken()
	if err != nil {
		log.Printf("password reset token: %v", err)
		c.JSON(http.StatusOK, body)
		return
	}
	if err := s.Store.SavePasswordReset(u.ID, hashVerifyToken(plain), time.Now().Add(resetLinkTTL)); err != nil {
		if !errors.Is(err, store.ErrResetLimited) {
			log.Printf("password reset save: user=%d: %v", u.ID, err)
		}
		c.JSON(http.StatusOK, body)
		return
	}
	if s.Mailer != nil {
		text := "你正在重置账号密码。重置码：" + plain + "\n" +
			"有效期 30 分钟，只能使用一次。如果不是你本人操作，请忽略这封邮件，原密码不会改变。"
		if err := s.Mailer.SendNotice(email, "重置密码", text); err != nil {
			log.Printf("password reset mail: %v", err)
		}
	}
	if s.ExposeVerifyToken {
		body["reset_token"] = plain
	}
	c.JSON(http.StatusOK, body)
}

type resetBody struct {
	Token       string `json:"token"`
	Phone       string `json:"phone"`
	Code        string `json:"code"`
	NewPassword string `json:"new_password"`
}

// resetPassword is POST /auth/password/reset. A mailed token, or a phone with its SMS
// code, proves control of the contact; then the new password is written, every session
// of the user ends, and the gateway forgets the user's cached keys.
func (s *Server) resetPassword(c *gin.Context) {
	var in resetBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if err := auth.CheckPassword(in.NewPassword); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.DisableLocalRegister || s.Store == nil || s.Auth == nil || s.Sessions == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	var user auth.UserRow
	via := ""
	switch {
	case strings.TrimSpace(in.Token) != "":
		id, err := s.Store.ConsumePasswordReset(hashVerifyToken(strings.TrimSpace(in.Token)))
		if err != nil {
			if errors.Is(err, store.ErrResetToken) {
				failCode(c, http.StatusBadRequest, "重置码无效或已过期", "RESET_TOKEN_INVALID")
				return
			}
			fail(c, http.StatusInternalServerError, "reset failed")
			return
		}
		u, err := s.Store.GetAdminUser(id)
		if err != nil {
			failCode(c, http.StatusBadRequest, "重置码无效或已过期", "RESET_TOKEN_INVALID")
			return
		}
		user, via = u, "email"
	case strings.TrimSpace(in.Phone) != "":
		phone, err := auth.NormalizePhone(in.Phone)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid phone")
			return
		}
		code := strings.TrimSpace(in.Code)
		if !smsDigits(code) {
			fail(c, http.StatusBadRequest, "invalid code")
			return
		}
		gate := s.phones()
		if gate == nil {
			failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
			return
		}
		if err := gate.TakePhoneCode(phone, hashVerifyToken(code)); err != nil {
			if errors.Is(err, store.ErrPhoneCodeExpired) {
				failCode(c, http.StatusUnauthorized, "code expired", "CODE_EXPIRED")
				return
			}
			fail(c, http.StatusUnauthorized, "invalid code")
			return
		}
		u, err := gate.LookupPhone(phone)
		if err != nil {
			fail(c, http.StatusUnauthorized, "invalid code")
			return
		}
		user, via = u, "sms"
	default:
		fail(c, http.StatusBadRequest, "token or phone is required")
		return
	}
	if !s.resetEligible(c, user) {
		failCode(c, http.StatusForbidden, "该账号不能自助重置密码，请联系管理员", "RESET_UNAVAILABLE")
		return
	}
	hash, err := auth.HashPassword(in.NewPassword)
	if err != nil {
		fail(c, http.StatusInternalServerError, "reset failed")
		return
	}
	if err := s.Store.SetPassword(user.ID, hash, false); err != nil {
		fail(c, http.StatusInternalServerError, "reset failed")
		return
	}
	// The password has changed, so the old sessions go after it: a login made with the
	// old password in between is removed as well.
	if err := s.Sessions.DeleteByUser(c.Request.Context(), user.ID); err != nil {
		failCode(c, http.StatusInternalServerError, "密码已更新，但旧会话未能全部作废，请联系管理员强制下线", "SESSION_REVOKE_FAILED")
		return
	}
	s.dropUserKeys(c, user.ID)
	_ = s.Store.AppendAudit(store.AuditRow{
		ActorUserID: user.ID,
		Action:      "auth.password.recover",
		TargetType:  "user",
		TargetID:    strconv.FormatInt(user.ID, 10),
		Result:      "ok",
		IP:          c.ClientIP(),
		RequestID:   requestID(c),
		Reason:      via,
	})
	c.JSON(http.StatusOK, gin.H{"reset": true})
}

func (s *Server) dropUserKeys(c *gin.Context, userID int64) {
	if s.Store == nil || s.Tokens == nil {
		return
	}
	if hashes, err := s.Store.ListTokenHashesByUser(userID); err == nil {
		s.Tokens.DropMany(c.Request.Context(), hashes)
	}
}

// ---- C4 / C5 / C6: operator actions on another user's account ---------------

// hasTenantBinding is true for an account that belongs to a customer tenant.
func hasTenantBinding(binds []store.TenantBinding) bool {
	for _, b := range binds {
		if b.TenantID > 0 {
			return true
		}
	}
	return false
}

// tempPasswordAlphabet leaves out look-alikes (0/O, 1/l/I).
const tempPasswordAlphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func newTempPassword() (string, error) {
	const n = 12
	for {
		out := make([]byte, n)
		var lower, upper, digit bool
		for i := range out {
			k, err := rand.Int(rand.Reader, big.NewInt(int64(len(tempPasswordAlphabet))))
			if err != nil {
				return "", err
			}
			ch := tempPasswordAlphabet[k.Int64()]
			out[i] = ch
			switch {
			case ch >= 'a' && ch <= 'z':
				lower = true
			case ch >= 'A' && ch <= 'Z':
				upper = true
			default:
				digit = true
			}
		}
		if lower && upper && digit {
			return string(out), nil
		}
	}
}

type adminResetBody struct {
	Password string `json:"password"`
}

// adminResetPassword is POST /iam/users/:id/reset-password. It writes a temporary
// password (the caller's, or a generated one returned once), ends every session of the
// user, and for a platform account switches on the forced change. A customer account
// keeps no forced-change flag: the gateway refuses the API keys of an account that
// still has to change its password, and an operator reset must not cut a customer's
// traffic. The response says which of the two happened.
func (s *Server) adminResetPassword(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetAdminUserRecord(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if cur.IdPID != nil {
		fail(c, http.StatusBadRequest, "cannot reset password for SSO user")
		return
	}
	ident, _ := identityFrom(c)
	if ident.User.ID == id {
		fail(c, http.StatusBadRequest, "use change password for your own account")
		return
	}
	var in adminResetBody
	// An empty body means "generate one".
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	plain, generated := in.Password, false
	if strings.TrimSpace(plain) == "" {
		p, err := newTempPassword()
		if err != nil {
			fail(c, http.StatusInternalServerError, "reset failed")
			return
		}
		plain, generated = p, true
	} else if err := auth.CheckPassword(plain); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	customer, err := s.Store.HasActiveTenantBinding(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, "reset failed")
		return
	}
	hash, err := auth.HashPassword(plain)
	if err != nil {
		fail(c, http.StatusInternalServerError, "reset failed")
		return
	}
	forced := !customer
	if err := s.Store.ResetAdminPassword(id, hash, forced); err != nil {
		notFoundOr500(c, err)
		return
	}
	if err := s.Sessions.DeleteByUser(c.Request.Context(), id); err != nil {
		failCode(c, http.StatusInternalServerError, "口令已重置，但会话未能作废，请再执行一次强制下线", "SESSION_REVOKE_FAILED")
		return
	}
	if forced {
		s.dropUserKeys(c, id)
	}
	out := gin.H{"reset": true, "forced_change": forced, "sessions_revoked": true}
	if generated {
		out["temp_password"] = plain
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, out)
}

// forceLogout is POST /iam/users/:id/force-logout. It ends every session of the user
// on every device; per-device choice is not offered.
func (s *Server) forceLogout(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetAdminUserRecord(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	ident, _ := identityFrom(c)
	if ident.User.ID == id {
		fail(c, http.StatusBadRequest, "use logout for your own session")
		return
	}
	if s.Sessions == nil {
		failCode(c, http.StatusServiceUnavailable, "session store unavailable", "SESSION_UNAVAILABLE")
		return
	}
	if err := s.Sessions.DeleteByUser(c.Request.Context(), id); err != nil {
		failCode(c, http.StatusInternalServerError, "会话未能作废，请重试", "SESSION_REVOKE_FAILED")
		return
	}
	c.JSON(http.StatusOK, gin.H{"revoked": true})
}
