package controlplane

import (
	"errors"
	"net/http"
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
	roles, err := s.Store.ListUserRolesDetailed(id)
	if err != nil {
		return userDTO{}, err
	}
	binds, err := s.Store.ListBindingsDetailed(id)
	if err != nil {
		return userDTO{}, err
	}
	source := "local"
	if u.IdPID != nil {
		if idp, err := s.Store.GetIdP(*u.IdPID); err == nil {
			source = idp.Type
		} else {
			source = "oidc"
		}
	}
	return toUserDTO(u, roles, binds, source), nil
}

func (s *Server) listUsers(c *gin.Context) {
	items, err := s.Store.ListAdminUsers()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]userDTO, 0, len(items))
	for _, u := range items {
		dto, err := s.loadUserDTO(u.ID)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		out = append(out, dto)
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
	id, err := s.Store.CreateAdminUser(name, hash, normalizeUserStatus(in.Status))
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
	if err := s.Store.UpdateAdminUser(id, name, status, hash); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "name already exists")
			return
		}
		notFoundOr500(c, err)
		return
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
