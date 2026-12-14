package controlplane

import (
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"errors"
	"net/http"
	"strings"
	"time"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

// PhoneGate is the phone lookup and one-time code store used by portal login.
type PhoneGate interface {
	LookupPhone(phone string) (auth.UserRow, error)
	IssuePhoneCode(phone, codeHash string, expire time.Time) error
	TakePhoneCode(phone, codeHash string) error
}

type storePhoneGate struct {
	s *store.Store
}

func (g storePhoneGate) LookupPhone(phone string) (auth.UserRow, error) {
	return g.s.GetAdminUserByPhone(phone)
}

func (g storePhoneGate) IssuePhoneCode(phone, codeHash string, expire time.Time) error {
	return g.s.SavePhoneCode(phone, codeHash, expire)
}

func (g storePhoneGate) TakePhoneCode(phone, codeHash string) error {
	return g.s.ConsumePhoneCode(phone, codeHash)
}

func (s *Server) phones() PhoneGate {
	if s.Phones != nil {
		return s.Phones
	}
	if s.Store != nil {
		return storePhoneGate{s.Store}
	}
	return nil
}

type phoneBody struct {
	Phone   string `json:"phone"`
	Purpose string `json:"purpose"`
}

func (s *Server) phoneStatus(c *gin.Context) {
	var in phoneBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	phone, err := auth.NormalizePhone(in.Phone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return
	}
	gate := s.phones()
	if gate == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	_, err = gate.LookupPhone(phone)
	if errors.Is(err, sql.ErrNoRows) {
		c.JSON(http.StatusOK, gin.H{"registered": false})
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "phone lookup failed")
		return
	}
	c.JSON(http.StatusOK, gin.H{"registered": true})
}

func (s *Server) sendLoginCode(c *gin.Context) {
	var in phoneBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	phone, err := auth.NormalizePhone(in.Phone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return
	}
	if strings.EqualFold(strings.TrimSpace(in.Purpose), "register") {
		s.sendRegisterCode(c, phone)
		return
	}
	gate := s.phones()
	if gate == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	u, err := gate.LookupPhone(phone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			failCode(c, http.StatusNotFound, "phone not registered", "PHONE_UNKNOWN")
			return
		}
		fail(c, http.StatusInternalServerError, "phone lookup failed")
		return
	}
	// purpose=reset is the forgot-password code. Same code table, same limits; it is
	// only refused for an account that cannot reset on its own.
	if strings.EqualFold(strings.TrimSpace(in.Purpose), "reset") && !s.resetEligible(c, u) {
		failCode(c, http.StatusForbidden, "该账号不能自助重置密码，请联系管理员", "RESET_UNAVAILABLE")
		return
	}
	s.issuePhoneCode(c, gate, phone)
}

func (s *Server) sendRegisterCode(c *gin.Context, phone string) {
	gate := s.phones()
	if gate == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	_, err := gate.LookupPhone(phone)
	if err == nil {
		failCode(c, http.StatusConflict, "phone already registered", "PHONE_TAKEN")
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusInternalServerError, "phone lookup failed")
		return
	}
	s.issuePhoneCode(c, gate, phone)
}

func (s *Server) issuePhoneCode(c *gin.Context, gate PhoneGate, phone string) {
	if s.Codes == nil && !s.ExposeVerifyToken {
		failCode(c, http.StatusServiceUnavailable, "sms unavailable", "SMS_UNAVAILABLE")
		return
	}
	plain, err := newSMSCode()
	if err != nil {
		fail(c, http.StatusInternalServerError, "sms failed")
		return
	}
	if err := gate.IssuePhoneCode(phone, hashVerifyToken(plain), time.Now().Add(5*time.Minute)); err != nil {
		if errors.Is(err, store.ErrPhoneCodeLimited) {
			failCode(c, http.StatusTooManyRequests, "sms limited", "SMS_LIMITED")
			return
		}
		fail(c, http.StatusInternalServerError, "sms failed")
		return
	}
	if s.Codes != nil {
		if err := s.Codes.SendLoginCode(phone, plain); err != nil {
			failCode(c, http.StatusBadGateway, "sms failed", "SMS_FAILED")
			return
		}
	}
	body := gin.H{"sent": true}
	if s.ExposeVerifyToken {
		body["dev_code"] = plain
	}
	c.JSON(http.StatusOK, body)
}

func (s *Server) loginBySMS(c *gin.Context, in loginBody) (int64, bool) {
	phone, err := auth.NormalizePhone(in.Phone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return 0, false
	}
	code := strings.TrimSpace(in.Code)
	if len(code) != 6 {
		fail(c, http.StatusUnauthorized, "invalid code")
		return 0, false
	}
	gate := s.phones()
	if gate == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return 0, false
	}
	if err := gate.TakePhoneCode(phone, hashVerifyToken(code)); err != nil {
		if errors.Is(err, store.ErrPhoneCodeExpired) {
			failCode(c, http.StatusUnauthorized, "code expired", "CODE_EXPIRED")
			return 0, false
		}
		fail(c, http.StatusUnauthorized, "invalid code")
		return 0, false
	}
	u, err := gate.LookupPhone(phone)
	if err != nil || u.Status != "active" {
		fail(c, http.StatusUnauthorized, "invalid code")
		return 0, false
	}
	return u.ID, true
}

func (s *Server) registerByPhone(c *gin.Context, in registerBody) {
	phone, err := auth.NormalizePhone(in.Phone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return
	}
	if in.Password != in.PasswordConfirm {
		fail(c, http.StatusBadRequest, "password mismatch")
		return
	}
	if err := auth.CheckPassword(in.Password); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	code := strings.TrimSpace(in.Code)
	if !smsDigits(code) {
		fail(c, http.StatusBadRequest, "invalid code")
		return
	}
	if s.DisableLocalRegister {
		fail(c, http.StatusForbidden, "register disabled")
		return
	}
	gate := s.phones()
	if s.Store == nil || s.Auth == nil || s.Sessions == nil || gate == nil {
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
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		fail(c, http.StatusInternalServerError, "register failed")
		return
	}
	accountName := strings.TrimSpace(in.DisplayName)
	if accountName == "" {
		accountName = phone
	}
	if _, err := store.NormalizeDisplayName(accountName); err != nil {
		fail(c, http.StatusBadRequest, "display_name is too long")
		return
	}
	created, err := s.Store.RegisterPhoneCustomer(store.PhoneRegister{
		Kind:         "personal",
		Phone:        phone,
		DisplayName:  accountName,
		PasswordHash: hash,
		BodyHash:     store.RegisterBodyHash("personal", phone, in.Password),
	})
	if err != nil {
		s.failRegister(c, err)
		return
	}
	s.finishRegister(c, created.UserID, created.TenantID, "", created.Replay, "auth.register")
}

func smsDigits(code string) bool {
	if len(code) != 6 {
		return false
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func newSMSCode() (string, error) {
	var buf [4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	n := binary.BigEndian.Uint32(buf[:]) % 1000000
	out := make([]byte, 6)
	for i := 5; i >= 0; i-- {
		out[i] = byte('0' + n%10)
		n /= 10
	}
	return string(out), nil
}

// CodeSender delivers a login code. Local setups can omit it and read dev_code instead.
type CodeSender interface {
	SendLoginCode(phone, code string) error
}
