package controlplane

import (
	"errors"
	"net/http"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type enterpriseEmailBody struct {
	Email string `json:"email"`
}

func (s *Server) bindEnterpriseEmail(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped || s.Store == nil {
		failCode(c, http.StatusForbidden, "personal tenant cannot bind an enterprise email", "ENTERPRISE_EMAIL_DENIED")
		return
	}
	ten, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Kind != store.TenantEnterprise {
		failCode(c, http.StatusForbidden, "personal tenant cannot bind an enterprise email", "ENTERPRISE_EMAIL_DENIED")
		return
	}
	var in enterpriseEmailBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	email, err := normalizeEmail(in.Email)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid email")
		return
	}
	owned, err := s.Store.TenantOwnsVerifiedDomain(tenantID, email)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !owned {
		failCode(c, http.StatusBadRequest, "enterprise email domain is not verified", "ENTERPRISE_DOMAIN")
		return
	}
	pending, err := s.Store.StageEnterpriseEmail(ident.User.ID, email)
	if err != nil {
		if errors.Is(err, store.ErrEmailTaken) {
			failCode(c, http.StatusConflict, "email already registered", "EMAIL_TAKEN")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	token := s.issueVerify(ident.User.ID, email)
	if token == "" {
		fail(c, http.StatusInternalServerError, "verify failed")
		return
	}
	status := "unverified"
	if pending {
		status = "verified"
	}
	body := gin.H{"email_status": status, "pending": pending}
	if !pending {
		body["email"] = email
	}
	if s.ExposeVerifyToken {
		body["verify_token"] = token
	}
	c.JSON(http.StatusOK, body)
}
