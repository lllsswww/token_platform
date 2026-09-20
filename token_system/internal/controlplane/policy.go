package controlplane

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/admission"
	"token_system/internal/snapshot"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

type rateLimitWrite struct {
	Scope     string `json:"scope"`
	ScopeID   int64  `json:"scope_id"`
	Metric    string `json:"metric"`
	Threshold int64  `json:"threshold"`
	Status    string `json:"status"`
}

type quotaWrite struct {
	Scope      string `json:"scope"`
	ScopeID    int64  `json:"scope_id"`
	Period     string `json:"period"`
	LimitValue int64  `json:"limit_value"`
	Status     string `json:"status"`
}

func (s *Server) admissionMeta(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"limit_combine": admission.NormalizeCombine(s.LimitCombine),
		"quota_unit":    "requests",
		"quota_period":  admission.PeriodMonthly,
		"redis":         s.Redis != nil,
	})
}

func (s *Server) listRateLimits(c *gin.Context) {
	items, err := s.Store.ListRateLimits()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.RateLimitPolicy, 0)
		tokenIDs := s.tokenIDsOfTenant(scopeID)
		for _, p := range items {
			if s.rateLimitVisible(p, scopeID, tokenIDs) {
				filtered = append(filtered, p)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createRateLimit(c *gin.Context) {
	var in rateLimitWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeRateLimit(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	id, err := s.Store.CreateRateLimit(p)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope and metric already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetRateLimit(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateRateLimit(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetRateLimit(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	var in rateLimitWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeRateLimit(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	p.ID = id
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	if err := s.Store.UpdateRateLimit(p); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope and metric already exists")
			return
		}
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetRateLimit(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteRateLimit(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetRateLimit(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	if err := s.Store.DeleteRateLimit(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) listQuotas(c *gin.Context) {
	items, err := s.Store.ListQuotas()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.QuotaPolicy, 0)
		tokenIDs := s.tokenIDsOfTenant(scopeID)
		for _, p := range items {
			if s.quotaVisible(p, scopeID, tokenIDs) {
				filtered = append(filtered, p)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createQuota(c *gin.Context) {
	var in quotaWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeQuota(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	id, err := s.Store.CreateQuota(p)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope and period already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetQuota(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateQuota(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetQuota(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	var in quotaWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeQuota(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	p.ID = id
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	if err := s.Store.UpdateQuota(p); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope and period already exists")
			return
		}
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetQuota(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteQuota(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetQuota(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	if err := s.Store.DeleteQuota(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) getCounters(c *gin.Context) {
	tenantID, _ := strconv.ParseInt(c.Query("tenant_id"), 10, 64)
	tokenID, _ := strconv.ParseInt(c.Query("token_id"), 10, 64)
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		if tenantID == 0 {
			tenantID = scopeID
		}
		if tenantID != scopeID {
			fail(c, http.StatusForbidden, "outside data scope")
			return
		}
		if tokenID > 0 {
			tok, err := s.Store.GetToken(tokenID)
			if err != nil || tok.TenantID != scopeID {
				fail(c, http.StatusForbidden, "outside data scope")
				return
			}
		}
	}
	dims := admission.Dims{TenantID: tenantID, TokenID: tokenID}
	now := time.Now()
	window := admission.WindowMinute(now)
	period := admission.PeriodMonth(now)
	rates, err := s.Store.ListEnabledRateLimits()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	quotas, err := s.Store.ListEnabledQuotas()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	combine := admission.NormalizeCombine(s.LimitCombine)
	rateSnap := enabledRateSnapshot(rates)
	quotaSnap := enabledQuotaSnapshot(quotas)

	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	counter := admission.NewStack(nil, admission.FailAllow, combine, 256)
	if s.Redis != nil {
		counter = admission.NewStack(admission.NewRedisCounter(s.Redis), admission.FailAllow, combine, 256)
	}

	type metricView struct {
		Metric    string `json:"metric"`
		Scope     string `json:"scope"`
		ScopeID   int64  `json:"scope_id"`
		Used      int64  `json:"used"`
		Threshold int64  `json:"threshold"`
		Unlimited bool   `json:"unlimited"`
	}
	outRates := make([]metricView, 0)
	for _, metric := range admission.RateMetrics {
		checks := admission.ResolveRate(rateSnap, dims, metric, combine)
		if len(checks) == 0 {
			outRates = append(outRates, metricView{Metric: metric, Unlimited: true})
			continue
		}
		for _, chk := range checks {
			key := admission.RateKey(chk.Scope, chk.ScopeID, metric, window)
			if metric == admission.MetricConcurrency {
				key = admission.ConcurrencyKey(chk.Scope, chk.ScopeID)
			}
			used, _ := counter.Read(ctx, key)
			outRates = append(outRates, metricView{
				Metric:    metric,
				Scope:     chk.Scope,
				ScopeID:   chk.ScopeID,
				Used:      used,
				Threshold: chk.Threshold,
			})
		}
	}

	type quotaView struct {
		Scope      string `json:"scope"`
		ScopeID    int64  `json:"scope_id"`
		Period     string `json:"period"`
		Used       int64  `json:"used"`
		LimitValue int64  `json:"limit_value"`
		Unlimited  bool   `json:"unlimited"`
	}
	outQuota := make([]quotaView, 0)
	qchecks := admission.ResolveQuota(quotaSnap, dims, combine)
	if len(qchecks) == 0 {
		outQuota = append(outQuota, quotaView{Period: admission.PeriodMonthly, Unlimited: true})
	} else {
		for _, chk := range qchecks {
			used, _ := counter.Read(ctx, admission.QuotaKey(chk.Scope, chk.ScopeID, period))
			outQuota = append(outQuota, quotaView{
				Scope:      chk.Scope,
				ScopeID:    chk.ScopeID,
				Period:     chk.Period,
				Used:       used,
				LimitValue: chk.Threshold,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"redis":         s.Redis != nil,
		"limit_combine": combine,
		"window":        window,
		"period":        period,
		"tenant_id":     tenantID,
		"token_id":      tokenID,
		"rates":         outRates,
		"quotas":        outQuota,
		"quota_unit":    "requests",
	})
}

func enabledRateSnapshot(items []store.RateLimitPolicy) []snapshot.RateLimitRule {
	out := make([]snapshot.RateLimitRule, 0, len(items))
	for _, p := range items {
		out = append(out, snapshot.RateLimitRule{Scope: p.Scope, ScopeID: p.ScopeID, Metric: p.Metric, Threshold: p.Threshold})
	}
	return out
}

func enabledQuotaSnapshot(items []store.QuotaPolicy) []snapshot.QuotaRule {
	out := make([]snapshot.QuotaRule, 0, len(items))
	for _, p := range items {
		out = append(out, snapshot.QuotaRule{Scope: p.Scope, ScopeID: p.ScopeID, Period: p.Period, LimitValue: p.LimitValue})
	}
	return out
}

func (s *Server) normalizeRateLimit(in rateLimitWrite) (store.RateLimitPolicy, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	metric := strings.ToLower(strings.TrimSpace(in.Metric))
	switch scope {
	case admission.ScopeGlobal, admission.ScopeTenant, admission.ScopeToken:
	default:
		return store.RateLimitPolicy{}, errors.New("scope must be global, tenant or token")
	}
	switch metric {
	case admission.MetricRPM, admission.MetricTPM, admission.MetricConcurrency:
	default:
		return store.RateLimitPolicy{}, errors.New("metric must be rpm, tpm or concurrency")
	}
	if in.Threshold <= 0 {
		return store.RateLimitPolicy{}, errors.New("threshold must be a positive integer")
	}
	scopeID := in.ScopeID
	if scope == admission.ScopeGlobal {
		scopeID = 0
	} else if scopeID <= 0 {
		return store.RateLimitPolicy{}, errors.New("scope_id is required")
	}
	if err := s.ensureScopeExists(scope, scopeID); err != nil {
		return store.RateLimitPolicy{}, err
	}
	return store.RateLimitPolicy{
		Scope:     scope,
		ScopeID:   scopeID,
		Metric:    metric,
		Threshold: in.Threshold,
		Status:    normalizeEnabled(in.Status),
	}, nil
}

func (s *Server) normalizeQuota(in quotaWrite) (store.QuotaPolicy, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	period := strings.ToLower(strings.TrimSpace(in.Period))
	if period == "" {
		period = admission.PeriodMonthly
	}
	switch scope {
	case admission.ScopeTenant, admission.ScopeToken:
	default:
		return store.QuotaPolicy{}, errors.New("scope must be tenant or token")
	}
	if period != admission.PeriodMonthly {
		return store.QuotaPolicy{}, errors.New("period must be monthly")
	}
	if in.LimitValue <= 0 {
		return store.QuotaPolicy{}, errors.New("limit_value must be a positive integer (monthly request count)")
	}
	if in.ScopeID <= 0 {
		return store.QuotaPolicy{}, errors.New("scope_id is required")
	}
	if err := s.ensureScopeExists(scope, in.ScopeID); err != nil {
		return store.QuotaPolicy{}, err
	}
	return store.QuotaPolicy{
		Scope:      scope,
		ScopeID:    in.ScopeID,
		Period:     period,
		LimitValue: in.LimitValue,
		Status:     normalizeEnabled(in.Status),
	}, nil
}

func (s *Server) ensureScopeExists(scope string, id int64) error {
	switch scope {
	case admission.ScopeGlobal:
		return nil
	case admission.ScopeTenant:
		_, err := s.Store.GetTenant(id)
		if err != nil {
			return errors.New("tenant not found")
		}
		return nil
	case admission.ScopeToken:
		_, err := s.Store.GetToken(id)
		if err != nil {
			return errors.New("token not found")
		}
		return nil
	default:
		return errors.New("invalid scope")
	}
}

func (s *Server) denyPolicyWrite(c *gin.Context, scope string, scopeID int64) bool {
	scopeTenant, scoped := s.scopeTenantID(c)
	if !scoped {
		return false
	}
	if scope == admission.ScopeGlobal {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	tenantID, err := s.policyTenantID(scope, scopeID)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return true
	}
	if tenantID != scopeTenant {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	return false
}

func (s *Server) policyTenantID(scope string, scopeID int64) (int64, error) {
	switch scope {
	case admission.ScopeTenant:
		return scopeID, nil
	case admission.ScopeToken:
		tok, err := s.Store.GetToken(scopeID)
		if err != nil {
			return 0, errors.New("token not found")
		}
		return tok.TenantID, nil
	default:
		return 0, errors.New("global policy is platform-only")
	}
}

func (s *Server) rateLimitVisible(p store.RateLimitPolicy, tenantID int64, tokenIDs map[int64]struct{}) bool {
	switch p.Scope {
	case admission.ScopeGlobal:
		return true
	case admission.ScopeTenant:
		return p.ScopeID == tenantID
	case admission.ScopeToken:
		_, ok := tokenIDs[p.ScopeID]
		return ok
	default:
		return false
	}
}

func (s *Server) quotaVisible(p store.QuotaPolicy, tenantID int64, tokenIDs map[int64]struct{}) bool {
	switch p.Scope {
	case admission.ScopeTenant:
		return p.ScopeID == tenantID
	case admission.ScopeToken:
		_, ok := tokenIDs[p.ScopeID]
		return ok
	default:
		return false
	}
}

func (s *Server) tokenIDsOfTenant(tenantID int64) map[int64]struct{} {
	out := map[int64]struct{}{}
	items, err := s.Store.ListTokens("", tenantID)
	if err != nil {
		return out
	}
	for _, t := range items {
		out[t.ID] = struct{}{}
	}
	return out
}

func normalizeEnabled(s string) string {
	if s == "disabled" {
		return "disabled"
	}
	return "enabled"
}

type validatePolicyWrite struct {
	Scope           string   `json:"scope"`
	ScopeID         int64    `json:"scope_id"`
	MaxTokensLimit  *int64   `json:"max_tokens_limit"`
	TemperatureMin  *float64 `json:"temperature_min"`
	TemperatureMax  *float64 `json:"temperature_max"`
	TopPMin         *float64 `json:"top_p_min"`
	TopPMax         *float64 `json:"top_p_max"`
	AllowSSE        *bool    `json:"allow_sse"`
	AllowTools      *bool    `json:"allow_tools"`
	AllowMultimodal *bool    `json:"allow_multimodal"`
	Status          string   `json:"status"`
}

func (s *Server) listValidatePolicies(c *gin.Context) {
	items, err := s.Store.ListValidatePolicies()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.ValidatePolicy, 0)
		tokenIDs := s.tokenIDsOfTenant(scopeID)
		for _, p := range items {
			if s.validatePolicyVisible(p, scopeID, tokenIDs) {
				filtered = append(filtered, p)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createValidatePolicy(c *gin.Context) {
	var in validatePolicyWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeValidatePolicy(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	id, err := s.Store.CreateValidatePolicy(p)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope already has a validate policy")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetValidatePolicy(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateValidatePolicy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetValidatePolicy(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	var in validatePolicyWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeValidatePolicy(in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	p.ID = id
	if s.denyPolicyWrite(c, p.Scope, p.ScopeID) {
		return
	}
	if err := s.Store.UpdateValidatePolicy(p); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same scope already has a validate policy")
			return
		}
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetValidatePolicy(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteValidatePolicy(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetValidatePolicy(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyPolicyWrite(c, cur.Scope, cur.ScopeID) {
		return
	}
	if err := s.Store.DeleteValidatePolicy(id); err != nil {
		notFoundOr500(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) normalizeValidatePolicy(in validatePolicyWrite) (store.ValidatePolicy, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	switch scope {
	case admission.ScopeGlobal, admission.ScopeTenant, admission.ScopeToken:
	default:
		return store.ValidatePolicy{}, errors.New("scope must be global, tenant or token")
	}
	scopeID := in.ScopeID
	if scope == admission.ScopeGlobal {
		scopeID = 0
	} else if scopeID <= 0 {
		return store.ValidatePolicy{}, errors.New("scope_id is required")
	}
	if err := s.ensureScopeExists(scope, scopeID); err != nil {
		return store.ValidatePolicy{}, err
	}
	if in.MaxTokensLimit != nil && *in.MaxTokensLimit < 1 {
		return store.ValidatePolicy{}, errors.New("max_tokens_limit must be >= 1")
	}
	if in.TemperatureMin != nil && in.TemperatureMax != nil && *in.TemperatureMin > *in.TemperatureMax {
		return store.ValidatePolicy{}, errors.New("temperature_min must be <= temperature_max")
	}
	if in.TopPMin != nil && in.TopPMax != nil && *in.TopPMin > *in.TopPMax {
		return store.ValidatePolicy{}, errors.New("top_p_min must be <= top_p_max")
	}
	allowSSE, allowTools, allowMulti := true, true, true
	if in.AllowSSE != nil {
		allowSSE = *in.AllowSSE
	}
	if in.AllowTools != nil {
		allowTools = *in.AllowTools
	}
	if in.AllowMultimodal != nil {
		allowMulti = *in.AllowMultimodal
	}
	return store.ValidatePolicy{
		Scope:           scope,
		ScopeID:         scopeID,
		MaxTokensLimit:  in.MaxTokensLimit,
		TemperatureMin:  in.TemperatureMin,
		TemperatureMax:  in.TemperatureMax,
		TopPMin:         in.TopPMin,
		TopPMax:         in.TopPMax,
		AllowSSE:        allowSSE,
		AllowTools:      allowTools,
		AllowMultimodal: allowMulti,
		Status:          normalizeEnabled(in.Status),
	}, nil
}

func (s *Server) validatePolicyVisible(p store.ValidatePolicy, tenantID int64, tokenIDs map[int64]struct{}) bool {
	switch p.Scope {
	case admission.ScopeGlobal:
		return true
	case admission.ScopeTenant:
		return p.ScopeID == tenantID
	case admission.ScopeToken:
		_, ok := tokenIDs[p.ScopeID]
		return ok
	default:
		return false
	}
}
