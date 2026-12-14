package controlplane

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/auth"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type userWrite struct {
	Name     string                `json:"name"`
	Password string                `json:"password"`
	Status   string                `json:"status"`
	RoleIDs  []int64               `json:"role_ids"`
	Bindings []store.TenantBinding `json:"bindings"`
}

type userDTO struct {
	ID          int64                 `json:"id"`
	Name        string                `json:"name"`
	Email       string                `json:"email,omitempty"`
	EmailStatus string                `json:"email_status,omitempty"`
	Status      string                `json:"status"`
	Source      string                `json:"source"`
	IdPID       *int64                `json:"idp_id,omitempty"`
	CreatedAt   string                `json:"created_at"`
	Roles       []store.AdminRole     `json:"roles"`
	Bindings    []store.TenantBinding `json:"bindings"`
}

func toUserDTO(u store.AdminUser, roles []store.AdminRole, binds []store.TenantBinding, source string) userDTO {
	if roles == nil {
		roles = []store.AdminRole{}
	}
	if binds == nil {
		binds = []store.TenantBinding{}
	}
	if source == "" {
		if u.IdPID != nil {
			source = "oidc"
		} else {
			source = "local"
		}
	}
	return userDTO{
		ID:          u.ID,
		Name:        u.Name,
		Email:       u.Email,
		EmailStatus: u.EmailStatus,
		Status:      u.Status,
		Source:      source,
		IdPID:       u.IdPID,
		CreatedAt:   u.CreatedAt.Format("2006-01-02 15:04:05"),
		Roles:       roles,
		Bindings:    binds,
	}
}

func (s *Server) loadUserDTO(id int64) (userDTO, error) {
	u, err := s.Store.GetAdminUserRecord(id)
	if err != nil {
		return userDTO{}, err
	}
	dtos, err := s.buildUserDTOs([]store.AdminUser{u})
	if err != nil {
		return userDTO{}, err
	}
	return dtos[0], nil
}

func (s *Server) listUsers(c *gin.Context) {
	if p, paged := pageRequest(c); paged {
		s.listUsersPaged(c, p)
		return
	}
	items, err := s.Store.ListAdminUsers()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.buildUserDTOs(items)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": out})
}

func (s *Server) createUser(c *gin.Context) {
	var in userWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	if len(in.Password) < 6 {
		fail(c, http.StatusBadRequest, "password must be at least 6 characters")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.GuardUserSurface(in.RoleIDs, in.Bindings); err != nil {
		failUserWrite(c, err)
		return
	}
	// The operator chose this password, so a platform account has to replace it at the
	// first sign-in. A customer account is left alone: the gateway refuses the API keys
	// of an account that still has to change its password.
	id, err := s.Store.CreateAdminUserMust(name, hash, normalizeUserStatus(in.Status), !hasTenantBinding(in.Bindings))
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "name already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.ReplaceUserRoles(id, in.RoleIDs); err != nil {
		failUserWrite(c, err)
		return
	}
	if err := s.Store.ReplaceUserBindings(id, in.Bindings); err != nil {
		failUserWrite(c, err)
		return
	}
	dto, err := s.loadUserDTO(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, dto)
}

func (s *Server) updateUser(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetAdminUserRecord(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in userWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	ident, _ := identityFrom(c)
	status := normalizeUserStatus(in.Status)
	if ident.User.ID == id && status != "active" {
		fail(c, http.StatusBadRequest, "cannot disable the current user")
		return
	}
	hash := ""
	if strings.TrimSpace(in.Password) != "" {
		if cur.IdPID != nil {
			fail(c, http.StatusBadRequest, "cannot change password for SSO user")
			return
		}
		if len(in.Password) < 6 {
			fail(c, http.StatusBadRequest, "password must be at least 6 characters")
			return
		}
		h, err := auth.HashPassword(in.Password)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		hash = h
	}
	roleIDs := in.RoleIDs
	if roleIDs == nil {
		roles, err := s.Store.ListUserRolesDetailed(id)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		roleIDs = make([]int64, 0, len(roles))
		for _, r := range roles {
			roleIDs = append(roleIDs, r.ID)
		}
	}
	binds := in.Bindings
	if binds == nil {
		binds, err = s.Store.ListBindingsDetailed(id)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.Store.GuardUserSurface(roleIDs, binds); err != nil {
		failUserWrite(c, err)
		return
	}
	// An operator setting someone else's password (C4): a platform account must change
	// it at the next sign-in, and every session of that user ends. Your own password,
	// and customer accounts (whose API keys the gateway would refuse), keep the old
	// behaviour apart from the session cut.
	otherPassword := hash != "" && ident.User.ID != id
	forced := otherPassword && !hasTenantBinding(binds)
	if err := s.Store.UpdateAdminUserMust(id, name, status, hash, forced); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "name already exists")
			return
		}
		notFoundOr500(c, err)
		return
	}
	if otherPassword {
		if s.Sessions != nil {
			if err := s.Sessions.DeleteByUser(c.Request.Context(), id); err != nil {
				failCode(c, http.StatusInternalServerError, "口令已更新，但会话未能作废，请对该用户执行强制下线", "SESSION_REVOKE_FAILED")
				return
			}
		}
		if forced {
			s.dropUserKeys(c, id)
		}
		_ = s.Store.AppendAudit(store.AuditRow{
			ActorUserID: ident.User.ID,
			Action:      "auth.password.reset",
			TargetType:  "user",
			TargetID:    strconv.FormatInt(id, 10),
			Result:      "ok",
			IP:          c.ClientIP(),
			RequestID:   requestID(c),
			Reason:      auditReason(c),
		})
	}
	if in.RoleIDs != nil {
		if err := s.Store.ReplaceUserRoles(id, in.RoleIDs); err != nil {
			failUserWrite(c, err)
			return
		}
	}
	if in.Bindings != nil {
		if err := s.Store.ReplaceUserBindings(id, in.Bindings); err != nil {
			failUserWrite(c, err)
			return
		}
	}
	dto, err := s.loadUserDTO(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, dto)
}

func failUserWrite(c *gin.Context, err error) {
	if errors.Is(err, store.ErrMixedIdentity) {
		fail(c, http.StatusConflict, "mixed identity")
		return
	}
	if errors.Is(err, store.ErrDuplicate) {
		fail(c, http.StatusConflict, "name already exists")
		return
	}
	fail(c, http.StatusBadRequest, err.Error())
}

func (s *Server) listRoles(c *gin.Context) {
	items, err := s.Store.ListRoles()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type roleWrite struct {
	Code   string `json:"code"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (s *Server) createRole(c *gin.Context) {
	var in roleWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	code := strings.TrimSpace(in.Code)
	name := strings.TrimSpace(in.Name)
	if code == "" || name == "" {
		fail(c, http.StatusBadRequest, "code and name are required")
		return
	}
	st := "active"
	if in.Status == "disabled" {
		st = "disabled"
	}
	id, err := s.Store.CreateRole(code, name, st)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "code already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	r, err := s.Store.GetRole(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, r)
}

func (s *Server) deleteRole(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.DeleteRole(id); err != nil {
		if errors.Is(err, store.ErrRoleInUse) {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listCapabilities(c *gin.Context) {
	items, err := s.Store.ListCapabilities()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getRoleCapabilities(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetRole(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	codes, err := s.Store.ListRoleCapabilityCodes(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"codes": codes})
}

type capsWrite struct {
	Codes []string `json:"codes"`
}

func (s *Server) putRoleCapabilities(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetRole(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	var in capsWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if old, err := s.Store.ListRoleCapabilityCodes(id); err == nil {
		auditCapture(c, gin.H{"role_id": id, "codes": old}, nil)
	}
	if err := s.Store.ReplaceRoleCapabilities(id, in.Codes); err != nil {
		if strings.HasPrefix(err.Error(), "unknown capability") {
			fail(c, http.StatusBadRequest, err.Error())
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	codes, err := s.Store.ListRoleCapabilityCodes(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	auditCapture(c, nil, gin.H{"role_id": id, "codes": codes})
	c.JSON(http.StatusOK, gin.H{"codes": codes})
}

func normalizeUserStatus(s string) string {
	if s == "disabled" {
		return "disabled"
	}
	return "active"
}
