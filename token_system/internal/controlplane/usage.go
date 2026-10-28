package controlplane

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type usageDTO struct {
	RequestID        string          `json:"request_id"`
	TenantID         int64           `json:"tenant_id"`
	TenantName       string          `json:"tenant_name,omitempty"`
	TokenID          int64           `json:"token_id"`
	TokenPrefix      string          `json:"token_prefix,omitempty"`
	Model            string          `json:"model"`
	ChannelID        int64           `json:"channel_id,omitempty"`
	ChannelName      string          `json:"channel_name,omitempty"`
	PromptTokens     int64           `json:"prompt_tokens"`
	CompletionTokens int64           `json:"completion_tokens"`
	TotalTokens      int64           `json:"total_tokens"`
	ExtraUsage       json.RawMessage `json:"extra_usage,omitempty"`
	StatusCode       int             `json:"status_code"`
	LatencyMs        int64           `json:"latency_ms"`
	IsRetry          bool            `json:"is_retry"`
	SourceIP         string          `json:"source_ip,omitempty"`
	UsageIncomplete  bool            `json:"usage_incomplete"`
	Status           string          `json:"status,omitempty"`
	SKUCode          string          `json:"sku_code,omitempty"`
	ResourceID       string          `json:"resource_id,omitempty"`
	CreatedAt        string          `json:"created_at"`
	OwnerUserID      int64           `json:"owner_user_id,omitempty"`
	OwnerName        string          `json:"owner_name,omitempty"`
}

func toUsageDTO(row store.UsageRow) usageDTO {
	return usageDTO{
		RequestID:        row.RequestID,
		TenantID:         row.TenantID,
		TenantName:       row.TenantName,
		TokenID:          row.TokenID,
		TokenPrefix:      row.TokenPrefix,
		Model:            row.Model,
		ChannelID:        row.ChannelID,
		ChannelName:      row.ChannelName,
		PromptTokens:     row.PromptTokens,
		CompletionTokens: row.CompletionTokens,
		TotalTokens:      row.TotalTokens,
		ExtraUsage:       row.ExtraUsage,
		StatusCode:       row.StatusCode,
		LatencyMs:        row.LatencyMs,
		IsRetry:          row.IsRetry,
		SourceIP:         row.SourceIP,
		UsageIncomplete:  row.UsageIncomplete,
		Status:           row.Status,
		SKUCode:          row.SKUCode,
		ResourceID:       row.ResourceID,
		CreatedAt:        row.CreatedAt.UTC().Format(time.RFC3339Nano),
		OwnerUserID:      row.OwnerUserID,
		OwnerName:        row.OwnerName,
	}
}

func (s *Server) listUsage(c *gin.Context) {
	q, ok := s.parseUsageQuery(c)
	if !ok {
		return
	}
	items, total, err := s.Store.ListUsageEvents(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]usageDTO, 0, len(items))
	for _, row := range items {
		out = append(out, toUsageDTO(row))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     out,
		"total":     total,
		"page":      q.Page,
		"page_size": q.PageSize,
	})
}

func (s *Server) getUsage(c *gin.Context) {
	rid := strings.TrimSpace(c.Param("request_id"))
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	row, err := s.Store.GetUsageEvent(rid)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, row.TenantID) {
		return
	}
	if owner, restricted := employeeOwner(c); restricted {
		tok, err := s.Store.GetToken(row.TokenID)
		if err != nil || tok.UserID == nil || *tok.UserID != owner {
			fail(c, http.StatusNotFound, "not found")
			return
		}
	}
	c.JSON(http.StatusOK, toUsageDTO(row))
}

func (s *Server) listMemberUsage(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		var ok bool
		if tenantID, ok = optionalInt64Query(c, "tenant_id"); !ok {
			return
		}
	}
	if tenantID <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return
	}
	if s.denyIfOutsideScope(c, tenantID) {
		return
	}
	month := strings.TrimSpace(c.Query("month"))
	if month == "" {
		month = time.Now().UTC().Format("2006-01")
	}
	if _, err := time.Parse("2006-01", month); err != nil {
		fail(c, http.StatusBadRequest, "month must be YYYY-MM")
		return
	}
	owner := int64(0)
	if id, restricted := employeeOwner(c); restricted {
		owner = id
	} else if raw := strings.TrimSpace(c.Query("owner_user_id")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			fail(c, http.StatusBadRequest, "invalid owner_user_id")
			return
		}
		owner = n
	}
	rows, err := s.Store.ListMemberMonthUsage(tenantID, owner, month)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, gin.H{
			"user_id":    row.UserID,
			"name":       row.Name,
			"email":      row.Email,
			"requests":   row.Requests,
			"tokens":     row.Tokens,
			"spent":      row.Spent,
			"budget_set": row.BudgetSet,
			"month":      month,
		})
	}
	c.JSON(http.StatusOK, gin.H{"month": month, "items": items})
}

func (s *Server) parseUsageQuery(c *gin.Context) (store.UsageQuery, bool) {
	q := store.UsageQuery{
		Model:     strings.TrimSpace(c.Query("model")),
		RequestID: strings.TrimSpace(c.Query("request_id")),
		Page:      intQuery(c, "page", 1),
		PageSize:  intQuery(c, "page_size", 20),
	}
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 20
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
	var ok bool
	if q.TenantID, ok = optionalInt64Query(c, "tenant_id"); !ok {
		return q, false
	}
	if q.TokenID, ok = optionalInt64Query(c, "token_id"); !ok {
		return q, false
	}
	if q.ChannelID, ok = optionalInt64Query(c, "channel_id"); !ok {
		return q, false
	}
	if q.From, ok = optionalTimeQuery(c, "from"); !ok {
		return q, false
	}
	if q.To, ok = optionalTimeQuery(c, "to"); !ok {
		return q, false
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		if q.TenantID != 0 && q.TenantID != scopeID {
			fail(c, http.StatusForbidden, "outside data scope")
			return q, false
		}
		q.TenantID = scopeID
	}
	if owner, restricted := employeeOwner(c); restricted {
		q.OwnerUserID = owner
	} else if q.OwnerUserID, ok = optionalInt64Query(c, "owner_user_id"); !ok {
		return q, false
	}
	switch strings.ToLower(strings.TrimSpace(c.Query("success_only"))) {
	case "1", "true", "yes":
		q.SuccessOnly = true
	}
	return q, true
}

func intQuery(c *gin.Context, key string, fallback int) int {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}

func optionalInt64Query(c *gin.Context, key string) (int64, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		fail(c, http.StatusBadRequest, "invalid "+key)
		return 0, false
	}
	return n, true
}

func optionalTimeQuery(c *gin.Context, key string) (time.Time, bool) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return time.Time{}, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02T15:04:05", raw); err == nil {
		return t.UTC(), true
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC(), true
	}
	fail(c, http.StatusBadRequest, "invalid "+key+" (use RFC3339)")
	return time.Time{}, false
}
