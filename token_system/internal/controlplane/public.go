package controlplane

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// DefaultPublicAPI is the only unauthenticated /api surface.
// register and login are the customer entry. verify-email completes that entry.
// Business routes stay on the login + capability group.
func DefaultPublicAPI() []string {
	return []string{
		"POST /api/v1/auth/login",
		"POST /api/v1/auth/logout",
		"GET /api/v1/auth/methods",
		"GET /api/v1/auth/sso/start",
		"GET /api/v1/auth/sso/callback",
		"POST /api/v1/auth/sso/callback",
		"POST /api/v1/auth/register",
		"POST /api/v1/auth/phone/status",
		"POST /api/v1/auth/sms/send",
		"POST /api/v1/auth/verify-email",
		"POST /api/v1/auth/password/forgot",
		"POST /api/v1/auth/password/reset",
		"POST /api/v1/kyc/face/callback",
		"GET /api/v1/kb/objects",
		"POST /api/v1/payments/callback",
		"POST /api/v1/payments/callback/:psp",
	}
}

func ParsePublicAPI(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) publicAllowed(method, path string) bool {
	list := s.PublicAPI
	if len(list) == 0 {
		list = DefaultPublicAPI()
	}
	key := method + " " + path
	for _, item := range list {
		if item == key {
			return true
		}
	}
	return false
}

func (s *Server) mountPublicAPI(api *gin.RouterGroup) {
	type ep struct {
		method string
		path   string
		h      gin.HandlerFunc
	}
	routes := []ep{
		{http.MethodPost, "/auth/login", s.login},
		{http.MethodPost, "/auth/logout", s.logout},
		{http.MethodGet, "/auth/methods", s.authMethods},
		{http.MethodGet, "/auth/sso/start", s.ssoStart},
		{http.MethodGet, "/auth/sso/callback", s.ssoCallback},
		{http.MethodPost, "/auth/sso/callback", s.ssoCallback},
		{http.MethodPost, "/auth/register", s.register},
		{http.MethodPost, "/auth/phone/status", s.phoneStatus},
		{http.MethodPost, "/auth/sms/send", s.sendLoginCode},
		{http.MethodPost, "/auth/verify-email", s.verifyEmail},
		{http.MethodPost, "/auth/password/forgot", s.forgotPassword},
		{http.MethodPost, "/auth/password/reset", s.resetPassword},
		{http.MethodPost, "/kyc/face/callback", s.faceKYCCallback},
		{http.MethodGet, "/kb/objects", s.downloadKBObject},
		{http.MethodPost, "/payments/callback", s.pspCallback},
		{http.MethodPost, "/payments/callback/:psp", s.pspCallback},
	}
	for _, rt := range routes {
		full := "/api/v1" + rt.path
		if !s.publicAllowed(rt.method, full) {
			continue
		}
		api.Handle(rt.method, rt.path, rt.h)
	}
}
