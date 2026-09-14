package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type tenantWrite struct {
	Name               string `json:"name"`
	Status             string `json:"status"`
	BillingCycle       string `json:"billing_cycle"`
	SettlementCurrency string `json:"settlement_currency"`
}

func (s *Server) listTenants(c *gin.Context) {
	items, err := s.Store.ListTenants()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.Tenant, 0, 1)
		for _, t := range items {
			if t.ID == scopeID {
				filtered = append(filtered, t)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) getTenant(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, t.ID) {
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) createTenant(c *gin.Context) {
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusForbidden, "outside data scope")
		return
	}
	var in tenantWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	id, err := s.Store.CreateTenant(store.Tenant{
		Name:               name,
		Status:             normalizeTenantStatus(in.Status),
		BillingCycle:       normalizeBillingCycle(in.BillingCycle),
		SettlementCurrency: normalizeCurrency(in.SettlementCurrency),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.ensureTenantAccount(id)
	c.JSON(http.StatusCreated, t)
}

func (s *Server) updateTenant(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	prev, err := s.Store.GetTenant(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, prev.ID) {
		return
	}
	var in tenantWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return
	}
	status := normalizeTenantStatus(in.Status)
	if err := s.Store.UpdateTenant(store.Tenant{
		ID:                 id,
		Name:               name,
		Status:             status,
		BillingCycle:       normalizeBillingCycle(in.BillingCycle),
		SettlementCurrency: normalizeCurrency(in.SettlementCurrency),
	}); err != nil {
		notFoundOr500(c, err)
		return
	}
	if prev.Status != status {
		hashes, err := s.Store.ListTokenHashesByTenant(id)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		s.Tokens.DropMany(c.Request.Context(), hashes)
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) lookupTokenByHash(c *gin.Context) {
	hash := strings.ToLower(strings.TrimSpace(c.Param("hash")))
	if len(hash) != 64 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	rec, err := s.Store.LookupByHash(hash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"token_id":      rec.TokenID,
		"tenant_id":     rec.TenantID,
		"status":        rec.Status,
		"expire_at":     rec.ExpireAt,
		"tenant_status": rec.TenantStatus,
	})
}

func (s *Server) touchToken(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if err := s.Store.TouchLastUsed(id); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func normalizeTenantStatus(s string) string {
	if s == "disabled" {
		return "disabled"
	}
	return "active"
}

func normalizeBillingCycle(s string) string {
	if strings.TrimSpace(s) == "" {
		return "monthly"
	}
	return "monthly"
}

func normalizeCurrency(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return "CNY"
	}
	return s
}
