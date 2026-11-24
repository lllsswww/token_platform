package controlplane

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"token_system/internal/auth"
	"token_system/internal/catalog"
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

type tenantCreate struct {
	tenantWrite
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	Password    string `json:"password"`
}

type tenantOwnerBody struct {
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	Password    string `json:"password"`
}

// tenantView is a tenant plus whether it is a customer.
// A row is opened only when a main login and a wallet both exist.
type tenantView struct {
	store.Tenant
	store.TenantCustomer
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
	views, err := s.decorateTenants(items)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": views})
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
	s.writeTenant(c, http.StatusOK, t)
}

func (s *Server) createTenant(c *gin.Context) {
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusForbidden, "outside data scope")
		return
	}
	var in tenantCreate
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	open, ok := s.customerOpenFrom(c, in.tenantWrite, in.Kind, in.DisplayName, in.Email, in.Phone, in.Password, true)
	if !ok {
		return
	}
	created, err := s.Store.OpenCustomer(open)
	if err != nil {
		s.failCustomerOpen(c, err)
		return
	}
	s.ensureTenantAccount(created.TenantID)
	t, err := s.Store.GetTenant(created.TenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeTenant(c, http.StatusCreated, t)
}

func (s *Server) attachTenantOwner(c *gin.Context) {
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusForbidden, "outside data scope")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	prev, err := s.Store.GetTenant(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	var in tenantOwnerBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	open, ok := s.customerOpenFrom(c, tenantWrite{Name: prev.Name}, prev.Kind, in.DisplayName, in.Email, in.Phone, in.Password, false)
	if !ok {
		return
	}
	created, err := s.Store.AttachTenantOwner(id, open)
	if err != nil {
		s.failCustomerOpen(c, err)
		return
	}
	s.ensureTenantAccount(created.TenantID)
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeTenant(c, http.StatusCreated, t)
}

func (s *Server) ensureTenantAccountRow(c *gin.Context) {
	if _, scoped := s.scopeTenantID(c); scoped {
		fail(c, http.StatusForbidden, "outside data scope")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := s.Store.GetTenant(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	if err := s.Store.EnsureTenantAccountRow(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	s.ensureTenantAccount(id)
	t, err := s.Store.GetTenant(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeTenant(c, http.StatusOK, t)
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
	s.writeTenant(c, http.StatusOK, t)
}

func (s *Server) suspendTenant(c *gin.Context) {
	s.setTenantStatus(c, store.TenantSuspended, store.ReasonManual, nil)
}

func (s *Server) unsuspendTenant(c *gin.Context) {
	s.setTenantStatus(c, store.TenantActive, "", nil)
}

func (s *Server) deleteTenant(c *gin.Context) {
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
	if err := s.releaseTenantInstances(c, id); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	gone, err := s.Store.DeleteTenant(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.Tokens != nil {
		s.Tokens.DropMany(c.Request.Context(), gone.TokenHashes)
	}
	if s.Sessions != nil {
		for _, uid := range gone.UserIDs {
			_ = s.Sessions.DeleteByUser(c.Request.Context(), uid)
		}
	}
	c.Status(http.StatusNoContent)
}

// releaseTenantInstances asks the cluster (or the local executor) to free
// resources this tenant still holds. Rows are removed afterwards by DeleteTenant.
func (s *Server) releaseTenantInstances(c *gin.Context, tenantID int64) error {
	if s.Catalog == nil {
		return nil
	}
	open, err := s.Store.ListTenantOpenInstances(tenantID)
	if err != nil || len(open) == 0 {
		return err
	}
	for _, inst := range open {
		if _, err := s.Catalog.ReleaseInstance(c.Request.Context(), inst.InstanceID); err != nil && !errors.Is(err, catalog.ErrNotFound) {
			return err
		}
	}
	return nil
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
	s.writeTenant(c, http.StatusOK, t)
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
	s.writeTenant(c, http.StatusOK, t)
}

func (s *Server) decorateTenants(items []store.Tenant) ([]tenantView, error) {
	if items == nil {
		items = []store.Tenant{}
	}
	ids := make([]int64, len(items))
	for i, t := range items {
		ids[i] = t.ID
	}
	facts, err := s.Store.TenantCustomerFacts(ids)
	if err != nil {
		return nil, err
	}
	out := make([]tenantView, 0, len(items))
	for _, t := range items {
		out = append(out, tenantView{Tenant: t, TenantCustomer: facts[t.ID]})
	}
	return out, nil
}

func (s *Server) writeTenant(c *gin.Context, status int, t store.Tenant) {
	views, err := s.decorateTenants([]store.Tenant{t})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if len(views) == 0 {
		fail(c, http.StatusInternalServerError, "tenant missing")
		return
	}
	c.JSON(status, views[0])
}

func (s *Server) customerOpenFrom(c *gin.Context, base tenantWrite, kind, displayName, email, phone, password string, requireName bool) (store.CustomerOpen, bool) {
	name := strings.TrimSpace(base.Name)
	if requireName && name == "" {
		fail(c, http.StatusBadRequest, "name is required")
		return store.CustomerOpen{}, false
	}
	kind = strings.TrimSpace(kind)
	if _, err := store.PortalMainRole(kind); err != nil {
		failCode(c, http.StatusBadRequest, "kind must be personal or enterprise", "KIND_REQUIRED")
		return store.CustomerOpen{}, false
	}
	displayName = strings.TrimSpace(displayName)
	if kind == store.TenantPersonal && displayName == "" {
		displayName = name
	}
	if displayName == "" {
		fail(c, http.StatusBadRequest, "display_name is required")
		return store.CustomerOpen{}, false
	}
	if err := auth.CheckPassword(password); err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return store.CustomerOpen{}, false
	}
	email = strings.TrimSpace(email)
	if email != "" {
		normalized, err := normalizeEmail(email)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid email")
			return store.CustomerOpen{}, false
		}
		email = normalized
	}
	phone = strings.TrimSpace(phone)
	if phone != "" {
		normalized, err := auth.NormalizePhone(phone)
		if err != nil {
			fail(c, http.StatusBadRequest, "invalid phone")
			return store.CustomerOpen{}, false
		}
		phone = normalized
	}
	if kind == store.TenantPersonal && phone == "" {
		failCode(c, http.StatusBadRequest, "phone is required", "PHONE_REQUIRED")
		return store.CustomerOpen{}, false
	}
	if email == "" && phone == "" {
		failCode(c, http.StatusBadRequest, "phone or email is required", "OWNER_CONTACT_REQUIRED")
		return store.CustomerOpen{}, false
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		fail(c, http.StatusInternalServerError, "register failed")
		return store.CustomerOpen{}, false
	}
	return store.CustomerOpen{
		TenantName:         name,
		Kind:               kind,
		BillingCycle:       base.BillingCycle,
		MeteringWindow:     base.MeteringWindow,
		SettlementCurrency: normalizeCurrency(base.SettlementCurrency),
		DisplayName:        displayName,
		Email:              email,
		Phone:              phone,
		PasswordHash:       hash,
	}, true
}

func (s *Server) failCustomerOpen(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrEmailTaken):
		failCode(c, http.StatusConflict, "email already registered", "EMAIL_TAKEN")
	case errors.Is(err, store.ErrPhoneTaken):
		failCode(c, http.StatusConflict, "phone already registered", "PHONE_TAKEN")
	case errors.Is(err, store.ErrDuplicate):
		failCode(c, http.StatusConflict, "login already registered", "LOGIN_TAKEN")
	case errors.Is(err, store.ErrOwnerExists):
		failCode(c, http.StatusConflict, "tenant already has a main account", "OWNER_EXISTS")
	case errors.Is(err, store.ErrEnterpriseEmail):
		failCode(c, http.StatusConflict, "email belongs to a verified enterprise domain", "ENTERPRISE_EMAIL")
	case errors.Is(err, store.ErrMixedIdentity):
		failCode(c, http.StatusConflict, "personal tenant already has a member", "MIXED_IDENTITY")
	case errors.Is(err, store.ErrPhoneRequired):
		failCode(c, http.StatusBadRequest, "phone is required", "PHONE_REQUIRED")
	case errors.Is(err, store.ErrOwnerContact):
		failCode(c, http.StatusBadRequest, "phone or email is required", "OWNER_CONTACT_REQUIRED")
	case errors.Is(err, store.ErrTenantKind):
		failCode(c, http.StatusBadRequest, "kind must be personal or enterprise", "KIND_REQUIRED")
	case errors.Is(err, store.ErrDisplayName):
		fail(c, http.StatusBadRequest, "display_name is required")
	case errors.Is(err, sql.ErrNoRows):
		fail(c, http.StatusNotFound, "not found")
	default:
		msg := err.Error()
		if msg == "invalid phone" || msg == "invalid email" || msg == "name is required" || msg == "display name too long" {
			fail(c, http.StatusBadRequest, msg)
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
	}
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
