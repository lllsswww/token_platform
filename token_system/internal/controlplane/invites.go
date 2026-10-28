package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/auth"
	"token_system/internal/notify"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func (s *Server) gateInviteUser(userID, tenantID int64) error {
	roles, err := s.Store.ListUserRoles(userID)
	if err != nil {
		return err
	}
	for _, role := range roles {
		if role.Status == "active" && !auth.IsPortalRole(role.Code) {
			return store.ErrBindingHeld
		}
	}
	binds, err := s.Store.ListUserBindings(userID)
	if err != nil {
		return err
	}
	_, already, err := store.BindingGate(binds, tenantID)
	if err != nil {
		return err
	}
	if already {
		return store.ErrAlreadyMember
	}
	return nil
}

func (s *Server) failInvite(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrBindingHeld):
		failCode(c, http.StatusConflict, "account is bound to another tenant", "BINDING_HELD")
	case errors.Is(err, store.ErrAlreadyMember):
		failCode(c, http.StatusConflict, "already a member", "ALREADY_MEMBER")
	case errors.Is(err, store.ErrInviteDeclined):
		failCode(c, http.StatusConflict, "invite declined", "INVITE_DECLINED")
	case errors.Is(err, store.ErrInviteRevoked):
		failCode(c, http.StatusConflict, "invite revoked", "INVITE_REVOKED")
	case errors.Is(err, store.ErrInviteUsed):
		failCode(c, http.StatusConflict, "invite used", "INVITE_USED")
	case errors.Is(err, store.ErrInviteExpired):
		failCode(c, http.StatusConflict, "invite expired", "INVITE_EXPIRED")
	case errors.Is(err, store.ErrInviteNotYours):
		failCode(c, http.StatusForbidden, "invite belongs to another account", "INVITE_NOT_YOURS")
	case errors.Is(err, sql.ErrNoRows):
		fail(c, http.StatusNotFound, "not found")
	default:
		fail(c, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) deliverInvite(c *gin.Context, ten store.Tenant, inviteID int64, user auth.UserRow) {
	if s.Notes == nil || inviteID <= 0 {
		return
	}
	inboxTenant := ten.ID
	if user.ID > 0 {
		if binds, err := s.Store.ListUserBindings(user.ID); err == nil {
			for _, b := range binds {
				if b.Status == "active" {
					inboxTenant = b.TenantID
					break
				}
			}
		}
	}
	ev, ok := notify.InviteEvent(inboxTenant, inviteID, ten.Name)
	if !ok {
		return
	}
	emailOn, err := s.Notes.EmailEnabled(c.Request.Context(), ten.ID, notify.TypeInvite)
	if err != nil {
		emailOn = false
	}
	if user.ID <= 0 {
		return
	}
	_ = s.Notes.EmitTo(c.Request.Context(), ev, []notify.Recipient{{UserID: user.ID, Email: user.Email}}, emailOn)
}

func (s *Server) listInvites(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	items, err := s.Store.ListOpenInvites(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.InviteRow{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) revokeInvite(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.RevokeInvite(tenantID, id); err != nil {
		s.failInvite(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": id, "status": "revoked"})
}

func (s *Server) listMyInvites(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	items, err := s.Store.ListInvitesForUser(ident.User.ID, ident.User.Email, ident.User.Phone)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.InviteRow{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type acceptInviteBody struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
}

func (s *Server) acceptInvite(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var in acceptInviteBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	code := strings.TrimSpace(in.Code)
	if in.ID <= 0 && code == "" {
		fail(c, http.StatusBadRequest, "id or code is required")
		return
	}
	row, err := s.Store.AcceptInvite(ident.User.ID, in.ID, store.HashSecret(code))
	if err != nil {
		s.failInvite(c, err)
		return
	}
	s.markInviteRead(c, ident.User.ID, row.ID)
	body := gin.H{"id": row.ID, "tenant_id": row.TenantID, "tenant_name": row.TenantName}
	if s.Auth != nil {
		if next, err := s.Auth.CurrentUser(c.Request.Context(), ident.User.ID); err == nil {
			body["user"] = next.User
			body["roles"] = next.Roles
			body["capabilities"] = next.Capabilities
			body["data_scope"] = next.DataScope
			body["must_change_password"] = next.MustChangePassword
		}
	}
	c.JSON(http.StatusOK, body)
}

func (s *Server) declineInvite(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var in acceptInviteBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	code := strings.TrimSpace(in.Code)
	if in.ID <= 0 && code == "" {
		fail(c, http.StatusBadRequest, "id or code is required")
		return
	}
	row, err := s.Store.DeclineInvite(ident.User.ID, in.ID, store.HashSecret(code))
	if err != nil {
		s.failInvite(c, err)
		return
	}
	s.markInviteRead(c, ident.User.ID, row.ID)
	_ = s.Store.AppendAudit(store.AuditRow{
		ActorUserID: ident.User.ID,
		Action:      "member.invite.decline",
		TargetType:  "invite",
		TargetID:    strconv.FormatInt(row.ID, 10),
		Result:      "ok",
	})
	c.JSON(http.StatusOK, gin.H{"id": row.ID, "status": "declined"})
}

func (s *Server) markInviteRead(c *gin.Context, userID, inviteID int64) {
	if s.Notes == nil || inviteID <= 0 {
		return
	}
	_ = s.Notes.MarkInviteRead(c.Request.Context(), userID, inviteID)
}
