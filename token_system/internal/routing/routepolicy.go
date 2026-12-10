package routing

import "token_system/internal/snapshot"

// ProcessPolicy is the process environment. A policy row can only tighten it.
type ProcessPolicy struct {
	Attempts int
	Sticky   string
	Cache    string
}

// EffectivePolicy is what one request uses after field-level merge.
type EffectivePolicy struct {
	Attempts int
	Sticky   string
	Cache    string
}

// ResolvePolicy merges enabled rows from wide to narrow.
// Empty fields stay on the wider layer. A row cannot raise attempts,
// turn sticky on, or turn the exact cache on.
func ResolvePolicy(rows []snapshot.RoutePolicy, tenantID int64, model string, proc ProcessPolicy) EffectivePolicy {
	attempts := proc.Attempts
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 3 {
		attempts = 3
	}
	sticky := proc.Sticky
	if sticky != "user" {
		sticky = "off"
	}
	cache := proc.Cache
	if cache != "exact" {
		cache = "off"
	}
	eff := EffectivePolicy{Attempts: attempts, Sticky: sticky, Cache: cache}
	apply := func(row snapshot.RoutePolicy) {
		if row.FailoverAttempts != nil {
			n := *row.FailoverAttempts
			if n >= 1 && n <= 3 && n <= attempts {
				eff.Attempts = n
			}
		}
		if row.Sticky == "off" {
			eff.Sticky = "off"
		}
		if row.Cache == "off" {
			eff.Cache = "off"
		}
	}
	for _, row := range rows {
		if row.Scope == "model" && row.TenantID == 0 && row.PublicModel == model {
			apply(row)
		}
	}
	if tenantID > 0 {
		for _, row := range rows {
			if row.Scope == "tenant" && row.TenantID == tenantID && row.PublicModel == "" {
				apply(row)
			}
		}
		for _, row := range rows {
			if row.Scope == "tenant_model" && row.TenantID == tenantID && row.PublicModel == model {
				apply(row)
			}
		}
	}
	return eff
}
