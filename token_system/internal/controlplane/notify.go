package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/notify"

	"github.com/gin-gonic/gin"
)

func (s *Server) listNotifications(c *gin.Context) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	_, scoped := s.scopeTenantID(c)
	filter, ok := notificationFilter(c, scoped)
	if !ok {
		return
	}
	if tenantID, scoped := s.scopeTenantID(c); scoped {
		page, err := s.Notes.ListInbox(c.Request.Context(), ident.User.ID, tenantID, filter)
		if err != nil {
			fail(c, http.StatusInternalServerError, "notifications unavailable")
			return
		}
		attachActions(&page, ident.Has)
		c.JSON(http.StatusOK, page)
		return
	}
	if !ident.Has("notify.admin.read") {
		fail(c, http.StatusForbidden, "missing capability notify.admin.read")
		return
	}
	tenantID, ok := optionalTenantQuery(c)
	if !ok {
		return
	}
	page, err := s.Notes.ListAdmin(c.Request.Context(), tenantID, filter)
	if err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, page)
}

func attachActions(page *notify.InboxPage, has func(string) bool) {
	if page == nil {
		return
	}
	for i := range page.Items {
		if act, ok := notify.PickAction(page.Items[i].Type, has); ok {
			page.Items[i].Action = &act
		}
	}
}

func notificationFilter(c *gin.Context, portal bool) (notify.ListFilter, bool) {
	var f notify.ListFilter
	f.Type = strings.TrimSpace(c.Query("type"))
	if f.Type != "" && !notify.ValidType(f.Type) {
		fail(c, http.StatusBadRequest, "invalid type")
		return f, false
	}
	f.Category = strings.TrimSpace(c.Query("category"))
	if !notify.ValidCategory(f.Category) {
		fail(c, http.StatusBadRequest, "invalid category")
		return f, false
	}
	f.Q = strings.TrimSpace(c.Query("q"))
	if len(f.Q) > 80 {
		fail(c, http.StatusBadRequest, "q is too long")
		return f, false
	}
	var ok bool
	if f.From, ok = optionalTimeQuery(c, "from"); !ok {
		return f, false
	}
	f.HasFrom = !f.From.IsZero()
	if f.To, ok = optionalTimeQuery(c, "to"); !ok {
		return f, false
	}
	f.HasTo = !f.To.IsZero()
	if portal {
		f.Unread = strings.TrimSpace(c.Query("unread"))
		switch f.Unread {
		case "", "0", "1":
		default:
			fail(c, http.StatusBadRequest, "invalid unread")
			return f, false
		}
	}
	return f, true
}

func (s *Server) readNotification(c *gin.Context) {
	s.markNotification(c, false)
}

func (s *Server) readAllNotifications(c *gin.Context) {
	s.markNotification(c, true)
}

func (s *Server) markNotification(c *gin.Context, all bool) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	var err error
	if all {
		err = s.Notes.MarkAllRead(c.Request.Context(), ident.User.ID, tenantID)
	} else {
		id, ok := pathID(c)
		if !ok {
			return
		}
		err = s.Notes.MarkRead(c.Request.Context(), ident.User.ID, tenantID, id)
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) listNotificationSubs(c *gin.Context) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	tenantID, ok := s.subscriptionTenant(c, 0)
	if !ok {
		return
	}
	items, err := s.Notes.ListSubscriptions(c.Request.Context(), tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	configured, err := s.Notes.FeishuConfigured(c.Request.Context(), tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "tenant_id": tenantID, "feishu_configured": configured})
}

type feishuDestBody struct {
	URL     string  `json:"url"`
	Webhook *string `json:"webhook"`
}

func (s *Server) putFeishuDestination(c *gin.Context) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	var in feishuDestBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Webhook != nil {
		fail(c, http.StatusBadRequest, "webhook is configured on the server")
		return
	}
	target, err := notify.NormalizeFeishuURL(in.URL)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	tenantID, ok := s.subscriptionTenant(c, 0)
	if !ok {
		return
	}
	if _, scoped := s.scopeTenantID(c); !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	if err := s.Notes.SetFeishuDestination(c.Request.Context(), tenantID, target); err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"configured": target != ""})
}

type subscriptionBody struct {
	TenantID int64   `json:"tenant_id"`
	Type     string  `json:"type"`
	Channel  string  `json:"channel"`
	Status   string  `json:"status"`
	Webhook  *string `json:"webhook"`
}

func (s *Server) putNotificationSub(c *gin.Context) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	var in subscriptionBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Webhook != nil {
		fail(c, http.StatusBadRequest, "webhook is configured on the server")
		return
	}
	tenantID, ok := s.subscriptionTenant(c, in.TenantID)
	if !ok {
		return
	}
	if _, _, _, err := notify.NormalizeSub(in.Type, in.Channel, in.Status); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Notes.SetSubscription(c.Request.Context(), tenantID, in.Type, in.Channel, in.Status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusBadRequest, "tenant_id is required")
			return
		}
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) listNotificationDeliveries(c *gin.Context) {
	if s.Notes == nil {
		failCode(c, http.StatusServiceUnavailable, "notifications unavailable", "NOTIFICATIONS_UNAVAILABLE")
		return
	}
	status := strings.TrimSpace(c.Query("status"))
	if !notify.ValidDeliveryStatus(status) {
		fail(c, http.StatusBadRequest, "invalid status")
		return
	}
	channel := strings.TrimSpace(c.Query("channel"))
	if !notify.ValidChannel(channel) {
		fail(c, http.StatusBadRequest, "invalid channel")
		return
	}
	typ := strings.TrimSpace(c.Query("type"))
	if typ != "" && !notify.ValidType(typ) {
		fail(c, http.StatusBadRequest, "invalid type")
		return
	}
	from, ok := optionalTimeQuery(c, "from")
	if !ok {
		return
	}
	to, ok := optionalTimeQuery(c, "to")
	if !ok {
		return
	}
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var tenantID int64
	if id, scoped := s.scopeTenantID(c); scoped {
		if !ident.Has("notify.write") {
			fail(c, http.StatusForbidden, "missing capability notify.write")
			return
		}
		tenantID = id
	} else {
		if !ident.Has("notify.admin.read") {
			fail(c, http.StatusForbidden, "missing capability notify.admin.read")
			return
		}
		tenantID, ok = optionalTenantQuery(c)
		if !ok {
			return
		}
	}
	beforeID, ok := optionalBeforeID(c)
	if !ok {
		return
	}
	items, hasMore, err := s.Notes.ListDeliveries(c.Request.Context(), notify.DeliveryFilter{
		TenantID: tenantID,
		Status:   status,
		Channel:  channel,
		Type:     typ,
		From:     from,
		To:       to,
		HasFrom:  !from.IsZero(),
		HasTo:    !to.IsZero(),
		Limit:    200,
		BeforeID: beforeID,
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, "notifications unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "has_more": hasMore})
}

func optionalBeforeID(c *gin.Context) (int64, bool) {
	raw := strings.TrimSpace(c.Query("before_id"))
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid before_id")
		return 0, false
	}
	return id, true
}

func (s *Server) subscriptionTenant(c *gin.Context, bodyTenant int64) (int64, bool) {
	if id, scoped := s.scopeTenantID(c); scoped {
		return id, true
	}
	if bodyTenant > 0 {
		return bodyTenant, true
	}
	return requiredTenantQuery(c)
}

func optionalTenantQuery(c *gin.Context) (int64, bool) {
	raw := strings.TrimSpace(c.Query("tenant_id"))
	if raw == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		fail(c, http.StatusBadRequest, "invalid tenant_id")
		return 0, false
	}
	return n, true
}

func requiredTenantQuery(c *gin.Context) (int64, bool) {
	raw := strings.TrimSpace(c.Query("tenant_id"))
	if raw == "" {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		fail(c, http.StatusBadRequest, "invalid tenant_id")
		return 0, false
	}
	return n, true
}
