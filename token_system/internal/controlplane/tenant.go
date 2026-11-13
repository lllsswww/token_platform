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
	MeteringWindow     string `json:"metering_window"`
	SettlementCurrency string `json:"settlement_currency"`
}

type tenantBillingWrite struct {
	BillingMode      string `json:"billing_mode"`
	GraceDays        *int   `json:"grace_days"`
	FailChargePolicy string `json:"fail_charge_policy"`
}

func (s *Server) listTenants(c *gin.Context) {
	if p, paged := pageRequest(c); paged {
		s.listTenantsPaged(c, p)
		return
	}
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
		Status:             store.TenantActive,
		BillingCycle:       store.NormalizeBillingCycle(in.BillingCycle),
		MeteringWindow:     store.NormalizeMeteringWindow(in.MeteringWindow),
		SettlementCurrency: normalizeCurrency(in.SettlementCurrency),
		BillingMode:        store.TenantPrepaid,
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
	if err := s.Store.UpdateTenant(store.Tenant{
		ID:                 id,
		Name:               name,
		BillingCycle:       store.NormalizeBillingCycle(in.BillingCycle),
		MeteringWindow:     store.NormalizeMeteringWindow(in.MeteringWindow),
		SettlementCurrency: normalizeCurrency(in.SettlementCurrency),
	}); err != nil {
		notFoundOr500(c, err)
		return
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) suspendTenant(c *gin.Context) {
	s.setTenantStatus(c, store.TenantSuspended, store.ReasonManual, nil)
}

func (s *Server) unsuspendTenant(c *gin.Context) {
	s.setTenantStatus(c, store.TenantActive, "", nil)
}

func (s *Server) setTenantStatus(c *gin.Context, status, reason string, graceUntil *struct{}) {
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
	if err := s.Store.SetTenantStatus(id, status, reason, nil); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if prev.Status != store.NormalizeTenantStatus(status) {
		s.dropTenantTokenCache(c, id)
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) updateTenantBilling(c *gin.Context) {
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
	var in tenantBillingWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	mode := store.NormalizeBillingMode(in.BillingMode)
	if in.GraceDays != nil && *in.GraceDays < 0 {
		fail(c, http.StatusBadRequest, "grace_days must be >= 0")
		return
	}
	if mode == store.TenantPostpay && prev.BillingMode != store.TenantPostpay {
		if prev.Kind != store.TenantEnterprise {
			failCode(c, http.StatusForbidden, "personal tenant cannot use postpay", "POSTPAID_DENIED")
			return
		}
		ok, err := s.Store.TenantKYCVerified(prev.ID)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		if !ok {
			failCode(c, http.StatusForbidden, "kyc required", "KYC_REQUIRED")
			return
		}
	}
	policy := prev.FailChargePolicy
	if strings.TrimSpace(in.FailChargePolicy) != "" {
		policy = store.NormalizeFailChargePolicy(in.FailChargePolicy)
	}
	if err := s.Store.UpdateTenantBilling(id, mode, in.GraceDays, policy); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, t)
}

func (s *Server) dropTenantTokenCache(c *gin.Context, tenantID int64) {
	hashes, err := s.Store.ListTokenHashesByTenant(tenantID)
	if err != nil {
		return
	}
	s.Tokens.DropMany(c.Request.Context(), hashes)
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
	blocked, _ := s.Store.HashBlacklisted(hash, rec.TokenPrefix)
	c.JSON(http.StatusOK, gin.H{
		"token_id":         rec.TokenID,
		"tenant_id":        rec.TenantID,
		"user_id":          rec.UserID,
		"status":           rec.Status,
		"expire_at":        rec.ExpireAt,
		"tenant_status":    rec.TenantStatus,
		"tenant_reason":    rec.TenantReason,
		"cidrs":            rec.CIDRs,
		"rotate_peer_hash": rec.RotatePeerHash,
		"rotate_expire_at": rec.RotateExpireAt,
		"token_prefix":     rec.TokenPrefix,
		"blacklisted":      blocked,
		"password_pending": rec.PasswordPending,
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

func normalizeCurrency(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if s == "" {
		return "CNY"
	}
	return s
}
