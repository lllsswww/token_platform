package controlplane

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type Mailer interface {
	SendVerify(to, token string) error
	SendNotice(to, subject, body string) error
}

type FakeMailer struct {
	Last map[string]string
	// Bodies holds the text of the last notice per address (key "notice:<to>").
	Bodies map[string]string
}

func (m *FakeMailer) SendVerify(to, token string) error {
	if m.Last == nil {
		m.Last = map[string]string{}
	}
	m.Last[to] = token
	log.Printf("portal mail fake: to=%s", to)
	return nil
}

func (m *FakeMailer) SendNotice(to, subject, body string) error {
	if m.Last == nil {
		m.Last = map[string]string{}
	}
	if m.Bodies == nil {
		m.Bodies = map[string]string{}
	}
	m.Last["notice:"+to] = subject
	m.Bodies["notice:"+to] = body
	log.Printf("notify mail fake: to=%s subject=%s", to, subject)
	return nil
}

type registerBody struct {
	Path            string `json:"path"`
	TenantName      string `json:"tenant_name"`
	DisplayName     string `json:"display_name"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	PasswordConfirm string `json:"password_confirm"`
	Phone           string `json:"phone"`
	Code            string `json:"code"`
	Invite          string `json:"invite"`
	// Agree and AgreementVersion are read only when AGREEMENT is on (see
	// Server.AgreementVersion). AgreementVersion is the version the page showed.
	Agree            bool   `json:"agree"`
	AgreementVersion string `json:"agreement_version"`
}

type verifyBody struct {
	Token string `json:"token"`
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) < 6 || len(email) > 128 || strings.ContainsAny(email, " \t") {
		return "", errors.New("invalid email")
	}
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") {
		return "", errors.New("invalid email")
	}
	return email, nil
}

func (s *Server) register(c *gin.Context) {
	var in registerBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if !s.checkAgreement(c, in) {
		return
	}
	if strings.TrimSpace(in.Phone) != "" {
		s.registerByPhone(c, in)
		return
	}
	path := strings.ToLower(strings.TrimSpace(in.Path))
	if path == "" {
		if strings.TrimSpace(in.Invite) != "" {
			path = "join"
		} else if strings.TrimSpace(in.DisplayName) != "" && strings.TrimSpace(in.TenantName) == "" {
			path = "personal"
		} else {
			path = "enterprise"
		}
	}
	switch path {
	case "enterprise":
		s.registerEnterprise(c, in)
	case "personal":
		s.registerPersonal(c, in)
	case "join":
		s.registerJoin(c, in)
	default:
		fail(c, http.StatusBadRequest, "path must be enterprise, personal or join")
	}
}

func (s *Server) registerEnterprise(c *gin.Context, _ registerBody) {
	failCode(c, http.StatusForbidden, "enterprise admin is granted after review", "ENTERPRISE_APPLY_REQUIRED")
}

func (s *Server) registerPersonal(c *gin.Context, in registerBody) {
	email, hash, ok := s.prepareRegister(c, in)
	if !ok {
		return
	}
	created, err := s.Store.RegisterIndividual(store.IndividualRegister{
		DisplayName:  in.DisplayName,
		Email:        email,
		PasswordHash: hash,
		BodyHash:     store.RegisterBodyHash(strings.TrimSpace(in.DisplayName), email, in.Password),
	})
	if err != nil {
		s.failRegister(c, err)
		return
	}
	s.finishRegister(c, created.UserID, created.TenantID, email, created.Replay, "auth.register")
}

func (s *Server) registerJoin(c *gin.Context, in registerBody) {
	email, hash, ok := s.prepareRegister(c, in)
	if !ok {
		return
	}
	invite := strings.TrimSpace(in.Invite)
	joined, err := s.Store.JoinMember(store.MemberJoin{
		Email:        email,
		PasswordHash: hash,
		InviteCode:   invite,
		InviteHash:   hashInvite(invite),
		BodyHash:     store.RegisterBodyHash(invite, email, in.Password),
	})
	if err != nil {
		s.failRegister(c, err)
		return
	}
	if joined.Pending {
		s.recordAgreement(c, joined.UserID, joined.TenantID)
		if !joined.Replay {
			_ = s.Store.AppendAudit(store.AuditRow{
				ActorUserID: joined.UserID,
				Action:      "auth.join",
				TargetType:  "tenant",
				TargetID:    strconv.FormatInt(joined.TenantID, 10),
				Result:      "pending",
			})
		}
		failCode(c, http.StatusForbidden, "member pending", "MEMBER_PENDING")
		return
	}
	s.finishRegister(c, joined.UserID, joined.TenantID, email, joined.Replay, "auth.join")
}

func hashInvite(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	return store.HashSecret(code)
}

func (s *Server) prepareRegister(c *gin.Context, in registerBody) (string, string, bool) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid email")
		return "", "", false
	}
	if err := auth.CheckPassword(in.Password); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return "", "", false
	}
	if s.DisableLocalRegister {
		fail(c, http.StatusForbidden, "register disabled")
		return "", "", false
	}
	if s.Store == nil || s.Auth == nil || s.Sessions == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return "", "", false
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		fail(c, http.StatusInternalServerError, "register failed")
		return "", "", false
	}
	return email, hash, true
}

func (s *Server) failRegister(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrEmailTaken):
		failCode(c, http.StatusConflict, "email already registered", "EMAIL_TAKEN")
	case errors.Is(err, store.ErrPhoneTaken):
		failCode(c, http.StatusConflict, "phone already registered", "PHONE_TAKEN")
	case errors.Is(err, store.ErrEnterpriseEmail):
		failCode(c, http.StatusConflict, "email belongs to a verified enterprise domain", "ENTERPRISE_EMAIL")
	case errors.Is(err, store.ErrInviteExpired):
		failCode(c, http.StatusConflict, "invite expired", "INVITE_EXPIRED")
	case errors.Is(err, store.ErrInviteUsed):
		failCode(c, http.StatusConflict, "invite used", "INVITE_USED")
	case errors.Is(err, store.ErrInviteDeclined):
		failCode(c, http.StatusConflict, "invite declined", "INVITE_DECLINED")
	case errors.Is(err, store.ErrInviteRevoked):
		failCode(c, http.StatusConflict, "invite revoked", "INVITE_REVOKED")
	case errors.Is(err, store.ErrInviteNeedsLogin):
		failCode(c, http.StatusConflict, "sign in to accept this invite", "INVITE_NEEDS_LOGIN")
	case errors.Is(err, store.ErrDomainUnverified):
		failCode(c, http.StatusConflict, "email domain is not verified", "DOMAIN_UNVERIFIED")
	case errors.Is(err, store.ErrDomainConflict):
		failCode(c, http.StatusConflict, "email domain conflict", "DOMAIN_CONFLICT")
	case errors.Is(err, store.ErrDisplayName):
		fail(c, http.StatusBadRequest, "display_name is required")
	default:
		log.Printf("portal register: %v", err)
		fail(c, http.StatusInternalServerError, "register failed")
	}
}

func (s *Server) finishRegister(c *gin.Context, userID, tenantID int64, email string, replay bool, action string) {
	s.ensureTenantAccount(tenantID)
	s.recordAgreement(c, userID, tenantID)
	if !replay {
		_ = s.Store.AppendAudit(store.AuditRow{
			ActorUserID: userID,
			Action:      action,
			TargetType:  "tenant",
			TargetID:    strconv.FormatInt(tenantID, 10),
			Result:      "ok",
		})
	}
	ident, err := s.Auth.CurrentUser(c.Request.Context(), userID)
	if err != nil {
		if errors.Is(err, auth.ErrMemberPending) {
			failCode(c, http.StatusForbidden, "member pending", "MEMBER_PENDING")
			return
		}
		fail(c, http.StatusInternalServerError, "register failed")
		return
	}
	sid, err := s.Sessions.Create(c.Request.Context(), userID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "session failed")
		return
	}
	s.setSessionCookie(c, sid, int(s.Sessions.TTL().Seconds()))
	s.appendLoginLog(c, store.LoginLogRow{UserID: userID, Entry: "portal", Method: "register", Result: "ok"})
	token := ""
	if ident.User.EmailStatus != "verified" {
		token = s.issueVerify(userID, email)
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	body := gin.H{
		"user":                   ident.User,
		"roles":                  ident.Roles,
		"capabilities":           ident.Capabilities,
		"data_scope":             ident.DataScope,
		"require_verified_email": s.RequireVerifiedEmail,
	}
	if token != "" && s.ExposeVerifyToken {
		body["verify_token"] = token
	}
	c.JSON(status, body)
}

func (s *Server) verifyEmail(c *gin.Context) {
	var in verifyBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	plain := strings.TrimSpace(in.Token)
	if plain == "" || s.Store == nil {
		fail(c, http.StatusBadRequest, "invalid token")
		return
	}
	if err := s.Store.ConsumeEmailVerify(hashVerifyToken(plain)); err != nil {
		if errors.Is(err, store.ErrVerifyToken) {
			fail(c, http.StatusBadRequest, "invalid token")
			return
		}
		if errors.Is(err, store.ErrEmailTaken) {
			failCode(c, http.StatusConflict, "email already registered", "EMAIL_TAKEN")
			return
		}
		fail(c, http.StatusInternalServerError, "verify failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"email_status": "verified"})
}

func (s *Server) resendVerify(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if ident.User.EmailStatus == "verified" {
		c.JSON(http.StatusOK, gin.H{"email_status": "verified"})
		return
	}
	email := strings.TrimSpace(ident.User.Email)
	if email == "" || s.Store == nil {
		fail(c, http.StatusBadRequest, "email is required")
		return
	}
	token := s.issueVerify(ident.User.ID, email)
	body := gin.H{"email_status": "unverified"}
	if token != "" && s.ExposeVerifyToken {
		body["verify_token"] = token
	}
	c.JSON(http.StatusOK, body)
}

func (s *Server) issueVerify(userID int64, email string) string {
	plain, err := newVerifyToken()
	if err != nil {
		log.Printf("portal verify token: %v", err)
		return ""
	}
	expire := time.Now().Add(24 * time.Hour)
	if err := s.Store.SaveEmailVerify(userID, hashVerifyToken(plain), expire); err != nil {
		log.Printf("portal verify save: %v", err)
		return ""
	}
	if s.Mailer != nil {
		if err := s.Mailer.SendVerify(email, plain); err != nil {
			log.Printf("portal verify mail: %v", err)
		}
	}
	return plain
}

func (s *Server) rejectUnverifiedEmail(c *gin.Context) bool {
	if !s.RequireVerifiedEmail {
		return false
	}
	ident, ok := identityFrom(c)
	if !ok {
		return false
	}
	if ident.User.EmailStatus != "unverified" {
		return false
	}
	failCode(c, http.StatusForbidden, "email not verified", "EMAIL_UNVERIFIED")
	return true
}

func newVerifyToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func hashVerifyToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
