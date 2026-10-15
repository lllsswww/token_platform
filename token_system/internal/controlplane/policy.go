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
	"github.com/shopspring/decimal"
)

type rateLimitWrite struct {
	Scope       string `json:"scope"`
	ScopeID     int64  `json:"scope_id"`
	Metric      string `json:"metric"`
	Threshold   int64  `json:"threshold"`
	Status      string `json:"status"`
	PublicModel string `json:"public_model"`
	Algo        string `json:"algo"`
	Action      string `json:"action"`
	DegradeTo   string `json:"degrade_to"`
	Window      int    `json:"window"`
	MaxWaitMs   int    `json:"max_wait_ms"`
	Priority    int    `json:"priority"`
}

type quotaWrite struct {
	Scope      string `json:"scope"`
	ScopeID    int64  `json:"scope_id"`
	Period     string `json:"period"`
	LimitValue int64  `json:"limit_value"`
	Status     string `json:"status"`
}

type spendBudgetWrite struct {
	TenantID    int64  `json:"tenant_id"`
	Scope       string `json:"scope"`
	ScopeID     int64  `json:"scope_id"`
	Period      string `json:"period"`
	LimitAmount string `json:"limit_amount"`
	Action      string `json:"action"`
	Status      string `json:"status"`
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
		userIDs := s.userIDsOfTenant(scopeID)
		for _, p := range items {
			if s.rateLimitVisible(p, scopeID, tokenIDs, userIDs) {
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
			fail(c, http.StatusConflict, "same scope, metric and model already exists")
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
			fail(c, http.StatusConflict, "same scope, metric and model already exists")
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

func (s *Server) listSpendBudgets(c *gin.Context) {
	items, err := s.Store.ListSpendBudgets()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.SpendBudget, 0)
		tokenIDs := s.tokenIDsOfTenant(scopeID)
		userIDs := s.userIDsOfTenant(scopeID)
		for _, p := range items {
			if s.spendBudgetVisible(p, scopeID, tokenIDs, userIDs) {
				filtered = append(filtered, p)
			}
		}
		items = filtered
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

func (s *Server) createSpendBudget(c *gin.Context) {
	var in spendBudgetWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeSpendBudget(c, in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.denySpendBudgetWrite(c, p) {
		return
	}
	id, err := s.Store.CreateSpendBudget(p)
	if err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same tenant, scope and period already exists")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out, err := s.Store.GetSpendBudget(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updateSpendBudget(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetSpendBudget(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denySpendBudgetWrite(c, cur) {
		return
	}
	var in spendBudgetWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	p, err := s.normalizeSpendBudget(c, in)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	p.ID = id
	if s.denySpendBudgetWrite(c, p) {
		return
	}
	if err := s.Store.UpdateSpendBudget(p); err != nil {
		if errors.Is(err, store.ErrDuplicate) {
			fail(c, http.StatusConflict, "same tenant, scope and period already exists")
			return
		}
		notFoundOr500(c, err)
		return
	}
	out, err := s.Store.GetSpendBudget(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) deleteSpendBudget(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	cur, err := s.Store.GetSpendBudget(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denySpendBudgetWrite(c, cur) {
		return
	}
	if err := s.Store.DeleteSpendBudget(id); err != nil {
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
	userID, _ := strconv.ParseInt(c.Query("user_id"), 10, 64)
	if userID > 0 {
		if scopeID, scoped := s.scopeTenantID(c); scoped {
			ok, err := s.Store.UserInTenant(userID, scopeID)
			if err != nil {
				fail(c, http.StatusInternalServerError, err.Error())
				return
			}
			if !ok {
				fail(c, http.StatusForbidden, "outside data scope")
				return
			}
		}
	}
	dims := admission.Dims{
		TenantID: tenantID,
		TokenID:  tokenID,
		UserID:   userID,
		Model:    strings.TrimSpace(c.Query("model")),
		API:      strings.TrimSpace(c.Query("api")),
	}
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
		Metric      string `json:"metric"`
		Scope       string `json:"scope"`
		ScopeID     int64  `json:"scope_id"`
		PublicModel string `json:"public_model,omitempty"`
		Algo        string `json:"algo,omitempty"`
		Used        int64  `json:"used"`
		Threshold   int64  `json:"threshold"`
		Unlimited   bool   `json:"unlimited"`
	}
	outRates := make([]metricView, 0)
	for _, metric := range admission.RateMetrics {
		checks := admission.ResolveRate(rateSnap, dims, metric, combine)
		if len(checks) == 0 {
			outRates = append(outRates, metricView{Metric: metric, Unlimited: true})
			continue
		}
		for _, chk := range checks {
			key := chk.StorageKey(now, window)
			used, _ := counter.ReadLevel(ctx, key, chk.Algo)
			outRates = append(outRates, metricView{
				Metric:      metric,
				Scope:       chk.Scope,
				ScopeID:     chk.ScopeID,
				PublicModel: chk.Dim,
				Algo:        admission.NormalizeAlgo(chk.Algo),
				Used:        used,
				Threshold:   chk.Threshold,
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
		out = append(out, rateSnapshotRule(p))
	}
	return out
}

func rateSnapshotRule(p store.RateLimitPolicy) snapshot.RateLimitRule {
	return snapshot.RateLimitRule{
		Scope:       p.Scope,
		ScopeID:     p.ScopeID,
		Metric:      p.Metric,
		Threshold:   p.Threshold,
		PublicModel: p.PublicModel,
		Algo:        p.Algo,
		Action:      p.Action,
		DegradeTo:   p.DegradeTo,
		Window:      p.Window,
		MaxWaitMs:   p.MaxWaitMs,
		Priority:    p.Priority,
	}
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
	case admission.ScopeGlobal, admission.ScopeTenant, admission.ScopeToken,
		admission.ScopeTenantModel, admission.ScopeTokenModel, admission.ScopeUser, admission.ScopeAPI:
	default:
		return store.RateLimitPolicy{}, errors.New("scope must be global, tenant, token, tenant_model, token_model, user or api")
	}
	switch metric {
	case admission.MetricRPM, admission.MetricTPM, admission.MetricConcurrency, admission.MetricQPS:
	default:
		return store.RateLimitPolicy{}, errors.New("metric must be rpm, tpm, concurrency or qps")
	}
	if in.Threshold <= 0 {
		return store.RateLimitPolicy{}, errors.New("threshold must be a positive integer")
	}
	algo := admission.NormalizeAlgo(in.Algo)
	if metric == admission.MetricConcurrency {
		algo = admission.AlgoFixed
	}
	action := admission.NormalizeAction(in.Action)
	if strings.TrimSpace(in.Algo) != "" && admission.NormalizeAlgo(in.Algo) == admission.AlgoFixed && !strings.EqualFold(strings.TrimSpace(in.Algo), admission.AlgoFixed) {
		return store.RateLimitPolicy{}, errors.New("algo must be fixed, sliding or token_bucket")
	}
	if strings.TrimSpace(in.Action) != "" && admission.NormalizeAction(in.Action) == admission.ActionDeny && !strings.EqualFold(strings.TrimSpace(in.Action), admission.ActionDeny) {
		return store.RateLimitPolicy{}, errors.New("action must be deny, queue or degrade")
	}
	scopeID := in.ScopeID
	model := strings.TrimSpace(in.PublicModel)
	switch scope {
	case admission.ScopeGlobal, admission.ScopeAPI:
		scopeID = 0
	default:
		if scopeID <= 0 {
			return store.RateLimitPolicy{}, errors.New("scope_id is required")
		}
	}
	switch scope {
	case admission.ScopeTenantModel, admission.ScopeTokenModel:
		if model == "" || len(model) > 128 {
			return store.RateLimitPolicy{}, errors.New("public_model is required")
		}
	case admission.ScopeAPI:
		model = strings.TrimRight(model, "/")
		if model == "" || !strings.HasPrefix(model, "/") || len(model) > 128 || strings.ContainsAny(model, " \t") {
			return store.RateLimitPolicy{}, errors.New("api path is required")
		}
	default:
		model = ""
	}
	degradeTo := ""
	maxWait := 0
	switch action {
	case admission.ActionDegrade:
		degradeTo = strings.TrimSpace(in.DegradeTo)
		if degradeTo == "" || len(degradeTo) > 128 {
			return store.RateLimitPolicy{}, errors.New("degrade_to is required")
		}
		if model != "" && degradeTo == model {
			return store.RateLimitPolicy{}, errors.New("degrade_to must be a different model")
		}
	case admission.ActionQueue:
		maxWait = in.MaxWaitMs
		if maxWait <= 0 {
			maxWait = 200
		}
		if maxWait > 2000 {
			return store.RateLimitPolicy{}, errors.New("max_wait_ms must be between 1 and 2000")
		}
	}
	window := 0
	if metric != admission.MetricConcurrency {
		if in.Window < 0 || in.Window > 3600 {
			return store.RateLimitPolicy{}, errors.New("window must be between 1 and 3600 seconds")
		}
		window = admission.NormalizeWindow(metric, in.Window)
	}
	if err := s.ensureScopeExists(scope, scopeID); err != nil {
		return store.RateLimitPolicy{}, err
	}
	return store.RateLimitPolicy{
		Scope:       scope,
		ScopeID:     scopeID,
		Metric:      metric,
		Threshold:   in.Threshold,
		PublicModel: model,
		Algo:        algo,
		Action:      action,
		DegradeTo:   degradeTo,
		Window:      window,
		MaxWaitMs:   maxWait,
		Priority:    in.Priority,
		Status:      normalizeEnabled(in.Status),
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

func (s *Server) normalizeSpendBudget(c *gin.Context, in spendBudgetWrite) (store.SpendBudget, error) {
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	period := strings.ToLower(strings.TrimSpace(in.Period))
	if period == "" {
		period = store.BudgetPeriodMonth
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = store.BudgetActionDeny
	}
	switch scope {
	case store.BudgetScopeTenant, store.BudgetScopeToken, store.BudgetScopeMember:
	default:
		return store.SpendBudget{}, errors.New("scope must be tenant, token or member")
	}
	if period != store.BudgetPeriodMonth {
		return store.SpendBudget{}, errors.New("period must be monthly")
	}
	if action != store.BudgetActionDeny && action != store.BudgetActionWarn {
		return store.SpendBudget{}, errors.New("action must be deny or warn")
	}
	if in.ScopeID <= 0 {
		return store.SpendBudget{}, errors.New("scope_id is required")
	}
	limit, err := decimal.NewFromString(strings.TrimSpace(in.LimitAmount))
	if err != nil || !limit.GreaterThan(decimal.Zero) {
		return store.SpendBudget{}, errors.New("limit_amount must be a positive decimal")
	}
	tenantID := in.TenantID
	switch scope {
	case store.BudgetScopeTenant:
		tenantID = in.ScopeID
		if err := s.ensureScopeExists(admission.ScopeTenant, in.ScopeID); err != nil {
			return store.SpendBudget{}, err
		}
	case store.BudgetScopeToken:
		tok, err := s.Store.GetToken(in.ScopeID)
		if err != nil {
			return store.SpendBudget{}, errors.New("token not found")
		}
		if tenantID <= 0 {
			tenantID = tok.TenantID
		} else if tenantID != tok.TenantID {
			return store.SpendBudget{}, errors.New("token does not belong to tenant")
		}
	case store.BudgetScopeMember:
		if err := s.ensureScopeExists(admission.ScopeUser, in.ScopeID); err != nil {
			return store.SpendBudget{}, err
		}
		if tenantID <= 0 {
			if scopeTenant, scoped := s.scopeTenantID(c); scoped {
				tenantID = scopeTenant
			}
		}
		if tenantID <= 0 {
			return store.SpendBudget{}, errors.New("tenant_id is required for member scope")
		}
		ok, err := s.Store.UserInTenant(in.ScopeID, tenantID)
		if err != nil {
			return store.SpendBudget{}, err
		}
		if !ok {
			return store.SpendBudget{}, errors.New("member does not belong to tenant")
		}
	}
	if tenantID <= 0 {
		return store.SpendBudget{}, errors.New("tenant_id is required")
	}
	return store.SpendBudget{
		TenantID:    tenantID,
		Scope:       scope,
		ScopeID:     in.ScopeID,
		Period:      period,
		LimitAmount: limit,
		Action:      action,
		Status:      normalizeEnabled(in.Status),
	}, nil
}

func (s *Server) denySpendBudgetWrite(c *gin.Context, p store.SpendBudget) bool {
	scopeTenant, scoped := s.scopeTenantID(c)
	if !scoped {
		return false
	}
	if p.TenantID != scopeTenant {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	switch p.Scope {
	case store.BudgetScopeTenant:
		return s.denyPolicyWrite(c, admission.ScopeTenant, p.ScopeID)
	case store.BudgetScopeToken:
		return s.denyPolicyWrite(c, admission.ScopeToken, p.ScopeID)
	case store.BudgetScopeMember:
		return s.denyPolicyWrite(c, admission.ScopeUser, p.ScopeID)
	default:
		fail(c, http.StatusBadRequest, "invalid scope")
		return true
	}
}

func (s *Server) spendBudgetVisible(p store.SpendBudget, tenantID int64, tokenIDs, userIDs map[int64]struct{}) bool {
	if p.TenantID != tenantID {
		return false
	}
	switch p.Scope {
	case store.BudgetScopeTenant:
		return p.ScopeID == tenantID
	case store.BudgetScopeToken:
		_, ok := tokenIDs[p.ScopeID]
		return ok
	case store.BudgetScopeMember:
		_, ok := userIDs[p.ScopeID]
		return ok
	default:
		return false
	}
}

func (s *Server) ensureScopeExists(scope string, id int64) error {
	switch scope {
	case admission.ScopeGlobal, admission.ScopeAPI:
		return nil
	case admission.ScopeTenant, admission.ScopeTenantModel:
		_, err := s.Store.GetTenant(id)
		if err != nil {
			return errors.New("tenant not found")
		}
		return nil
	case admission.ScopeToken, admission.ScopeTokenModel:
		_, err := s.Store.GetToken(id)
		if err != nil {
			return errors.New("token not found")
		}
		return nil
	case admission.ScopeUser:
		_, err := s.Store.GetAdminUser(id)
		if err != nil {
			return errors.New("user not found")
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
	if scope == admission.ScopeGlobal || scope == admission.ScopeAPI {
		fail(c, http.StatusForbidden, "outside data scope")
		return true
	}
	if scope == admission.ScopeUser {
		ok, err := s.Store.UserInTenant(scopeID, scopeTenant)
		if err != nil {
			fail(c, http.StatusBadRequest, err.Error())
			return true
		}
		if !ok {
			fail(c, http.StatusForbidden, "outside data scope")
			return true
		}
		return false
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
	case admission.ScopeTenant, admission.ScopeTenantModel:
		return scopeID, nil
	case admission.ScopeToken, admission.ScopeTokenModel:
		tok, err := s.Store.GetToken(scopeID)
		if err != nil {
			return 0, errors.New("token not found")
		}
		return tok.TenantID, nil
	default:
		return 0, errors.New("global policy is platform-only")
	}
}

func (s *Server) rateLimitVisible(p store.RateLimitPolicy, tenantID int64, tokenIDs, userIDs map[int64]struct{}) bool {
	switch p.Scope {
	case admission.ScopeGlobal, admission.ScopeAPI:
		return true
	case admission.ScopeTenant, admission.ScopeTenantModel:
		return p.ScopeID == tenantID
	case admission.ScopeToken, admission.ScopeTokenModel:
		_, ok := tokenIDs[p.ScopeID]
		return ok
	case admission.ScopeUser:
		_, ok := userIDs[p.ScopeID]
		return ok
	default:
		return false
	}
}

func (s *Server) userIDsOfTenant(tenantID int64) map[int64]struct{} {
	out := map[int64]struct{}{}
	items, err := s.Store.ListMembers(tenantID)
	if err != nil {
		return out
	}
	for _, m := range items {
		out[m.UserID] = struct{}{}
	}
	return out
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
