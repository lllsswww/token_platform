package admission

import (
	"strings"

	"token_system/internal/snapshot"
)

const (
	CombineInherit  = "inherit"
	CombineStricter = "stricter"
	FailAllow       = "allow"
	FailDeny        = "deny"

	ScopeGlobal      = "global"
	ScopeTenant      = "tenant"
	ScopeToken       = "token"
	ScopeTenantModel = "tenant_model"
	ScopeTokenModel  = "token_model"
	ScopeUser        = "user"
	ScopeAPI         = "api"

	MetricRPM         = "rpm"
	MetricTPM         = "tpm"
	MetricConcurrency = "concurrency"
	MetricQPS         = "qps"

	AlgoFixed       = "fixed"
	AlgoSliding     = "sliding"
	AlgoTokenBucket = "token_bucket"

	ActionDeny    = "deny"
	ActionQueue   = "queue"
	ActionDegrade = "degrade"

	PeriodMonthly = "monthly"
)

var RateMetrics = []string{MetricRPM, MetricTPM, MetricConcurrency, MetricQPS}

// Dims is filled from the auth context plus the request path and model.
// The limiter only walks the snapshot rule list against these values.
type Dims struct {
	TenantID int64
	TokenID  int64
	UserID   int64
	Model    string
	API      string
	Tokens   int64
}

type Check struct {
	Scope     string
	ScopeID   int64
	Metric    string
	Threshold int64
	Period    string
	Algo      string
	Action    string
	DegradeTo string
	Dim       string
	WindowSec int
	MaxWaitMs int
	Priority  int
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
	if scope == ScopeGlobal || scope == ScopeAPI {
		return 0
	}
	return id
}

func NormalizeAlgo(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case AlgoSliding:
		return AlgoSliding
	case AlgoTokenBucket:
		return AlgoTokenBucket
	default:
		return AlgoFixed
	}
}

func NormalizeAction(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case ActionQueue:
		return ActionQueue
	case ActionDegrade:
		return ActionDegrade
	default:
		return ActionDeny
	}
}

func NormalizeWindow(metric string, window int) int {
	if metric == MetricConcurrency {
		return 0
	}
	if window > 0 {
		if window > 3600 {
			return 3600
		}
		return window
	}
	if metric == MetricQPS {
		return 1
	}
	return 60
}

func clampWait(ms int) int {
	if ms <= 0 {
		return 200
	}
	if ms > 2000 {
		return 2000
	}
	return ms
}

func ResolveRate(rules []snapshot.RateLimitRule, dims Dims, metric, combine string) []Check {
	var global, tenant, token *snapshot.RateLimitRule
	extra := make([]Check, 0)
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
		default:
			if dim, ok := matchExtended(r, dims); ok {
				extra = append(extra, checkFromRule(r, dim))
			}
		}
	}
	layers := pickRate(global, tenant, token, combine)
	return append(layers, extra...)
}

func matchExtended(r *snapshot.RateLimitRule, dims Dims) (string, bool) {
	model := strings.TrimSpace(r.PublicModel)
	switch r.Scope {
	case ScopeTenantModel:
		if model == "" || r.ScopeID <= 0 || r.ScopeID != dims.TenantID || model != dims.Model {
			return "", false
		}
		return model, true
	case ScopeTokenModel:
		if model == "" || r.ScopeID <= 0 || r.ScopeID != dims.TokenID || model != dims.Model {
			return "", false
		}
		return model, true
	case ScopeUser:
		if r.ScopeID <= 0 || dims.UserID <= 0 || r.ScopeID != dims.UserID {
			return "", false
		}
		return "", true
	case ScopeAPI:
		if !sameAPI(model, dims.API) {
			return "", false
		}
		return strings.TrimRight(strings.TrimSpace(dims.API), "/"), true
	default:
		return "", false
	}
}

func sameAPI(rule, got string) bool {
	rule = strings.TrimRight(strings.TrimSpace(rule), "/")
	got = strings.TrimRight(strings.TrimSpace(got), "/")
	return rule != "" && rule == got
}

func checkFromRule(r *snapshot.RateLimitRule, dim string) Check {
	algo := NormalizeAlgo(r.Algo)
	if r.Metric == MetricConcurrency {
		algo = AlgoFixed
	}
	action := NormalizeAction(r.Action)
	window := 0
	if r.Metric != MetricConcurrency {
		window = NormalizeWindow(r.Metric, r.Window)
	}
	wait := 0
	if action == ActionQueue {
		wait = clampWait(r.MaxWaitMs)
	}
	return Check{
		Scope:     r.Scope,
		ScopeID:   ScopeKeyID(r.Scope, r.ScopeID),
		Metric:    r.Metric,
		Threshold: r.Threshold,
		Algo:      algo,
		Action:    action,
		DegradeTo: strings.TrimSpace(r.DegradeTo),
		Dim:       dim,
		WindowSec: window,
		MaxWaitMs: wait,
		Priority:  r.Priority,
	}
}

func pickRate(global, tenant, token *snapshot.RateLimitRule, combine string) []Check {
	layers := make([]Check, 0, 3)
	appendRule := func(r *snapshot.RateLimitRule) {
		if r == nil {
			return
		}
		layers = append(layers, checkFromRule(r, ""))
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
