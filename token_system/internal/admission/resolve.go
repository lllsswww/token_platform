package admission

import "token_system/internal/snapshot"

const (
	CombineInherit  = "inherit"
	CombineStricter = "stricter"
	FailAllow       = "allow"
	FailDeny        = "deny"

	ScopeGlobal = "global"
	ScopeTenant = "tenant"
	ScopeToken  = "token"

	MetricRPM         = "rpm"
	MetricTPM         = "tpm"
	MetricConcurrency = "concurrency"

	PeriodMonthly = "monthly"
)

var RateMetrics = []string{MetricRPM, MetricTPM, MetricConcurrency}

type Dims struct {
	TenantID int64
	TokenID  int64
	Tokens   int64
}

type Check struct {
	Scope     string
	ScopeID   int64
	Metric    string
	Threshold int64
	Period    string
}

func NormalizeCombine(v string) string {
	if v == CombineStricter {
		return CombineStricter
	}
	return CombineInherit
}

func NormalizeFailPolicy(v string) string {
	if v == FailDeny {
		return FailDeny
	}
	return FailAllow
}

func ScopeKeyID(scope string, id int64) int64 {
	if scope == ScopeGlobal {
		return 0
	}
	return id
}

func ResolveRate(rules []snapshot.RateLimitRule, dims Dims, metric, combine string) []Check {
	var global, tenant, token *snapshot.RateLimitRule
	for i := range rules {
		r := &rules[i]
		if r.Metric != metric || r.Threshold <= 0 {
			continue
		}
		switch r.Scope {
		case ScopeGlobal:
			global = r
		case ScopeTenant:
			if r.ScopeID == dims.TenantID {
				tenant = r
			}
		case ScopeToken:
			if r.ScopeID == dims.TokenID {
				token = r
			}
		}
	}
	return pickRate(global, tenant, token, combine)
}

func pickRate(global, tenant, token *snapshot.RateLimitRule, combine string) []Check {
	layers := make([]Check, 0, 3)
	appendRule := func(r *snapshot.RateLimitRule) {
		if r == nil {
			return
		}
		layers = append(layers, Check{
			Scope:     r.Scope,
			ScopeID:   ScopeKeyID(r.Scope, r.ScopeID),
			Metric:    r.Metric,
			Threshold: r.Threshold,
		})
	}
	if NormalizeCombine(combine) == CombineStricter {
		appendRule(token)
		appendRule(tenant)
		appendRule(global)
		return layers
	}
	if token != nil {
		appendRule(token)
		return layers
	}
	if tenant != nil {
		appendRule(tenant)
		return layers
	}
	appendRule(global)
	return layers
}

func ResolveQuota(rules []snapshot.QuotaRule, dims Dims, combine string) []Check {
	var tenant, token *snapshot.QuotaRule
	for i := range rules {
		r := &rules[i]
		if r.Period == "" {
			r.Period = PeriodMonthly
		}
		if r.Period != PeriodMonthly || r.LimitValue <= 0 {
			continue
		}
		switch r.Scope {
		case ScopeTenant:
			if r.ScopeID == dims.TenantID {
				tenant = r
			}
		case ScopeToken:
			if r.ScopeID == dims.TokenID {
				token = r
			}
		}
	}
	layers := make([]Check, 0, 2)
	appendRule := func(r *snapshot.QuotaRule) {
		if r == nil {
			return
		}
		layers = append(layers, Check{
			Scope:     r.Scope,
			ScopeID:   r.ScopeID,
			Metric:    "requests",
			Threshold: r.LimitValue,
			Period:    r.Period,
		})
	}
	if NormalizeCombine(combine) == CombineStricter {
		appendRule(token)
		appendRule(tenant)
		return layers
	}
	if token != nil {
		appendRule(token)
		return layers
	}
	appendRule(tenant)
	return layers
}
