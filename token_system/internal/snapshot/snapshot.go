package snapshot

import "encoding/json"

// Snapshot is the in-memory config the gateway reads on the hot path.
// Gateway never queries business SQL; it only swaps this structure.
type Snapshot struct {
	Version          string                   `json:"version"`
	Routes           map[string][]RouteTarget `json:"routes"`
	RateLimits       []RateLimitRule          `json:"rate_limits"`
	Quotas           []QuotaRule              `json:"quotas"`
	LimitCombine     string                   `json:"limit_combine,omitempty"`
	RouteSelector    string                   `json:"route_selector,omitempty"`
	Channels         []ChannelMeta            `json:"channels,omitempty"`
	TenantScopes     []TenantScope            `json:"tenant_scopes,omitempty"`
	TokenScopes      []TokenScope             `json:"token_scopes,omitempty"`
	OfflineModels    []string                 `json:"offline_models,omitempty"`
	OfflineTenants   []OfflineTenant          `json:"offline_tenants,omitempty"`
	ValidatePolicies []ValidatePolicy         `json:"validate_policies,omitempty"`
	SafetyRules      []SafetyRule             `json:"safety_rules,omitempty"`
	SafetyWords      []SafetyWord             `json:"safety_words,omitempty"`
	// RoutePolicies tighten failover, sticky routing, and the exact response cache.
	// Empty means the process environment variables still apply.
	RoutePolicies []RoutePolicy `json:"route_policies,omitempty"`
}

// TenantScope is written after provisioning. Empty Models means no extra restriction.
type TenantScope struct {
	TenantID int64    `json:"tenant_id"`
	Models   []string `json:"models,omitempty"`
}

// TokenScope is the Token-level public_model allow list. Empty Models means no extra restriction.
type TokenScope struct {
	TokenID int64    `json:"token_id"`
	Models  []string `json:"models,omitempty"`
}

// OfflineTenant is a tenant whose own mapping exists only on offline channels.
type OfflineTenant struct {
	TenantID int64    `json:"tenant_id"`
	Models   []string `json:"models,omitempty"`
}

// ValidatePolicy is a range / feature-flag rule pushed into the snapshot.
// Null numeric fields mean "not set on this row". Bools are always present.
type ValidatePolicy struct {
	Scope           string   `json:"scope"`
	ScopeID         int64    `json:"scope_id"`
	MaxTokensLimit  *int64   `json:"max_tokens_limit,omitempty"`
	TemperatureMin  *float64 `json:"temperature_min,omitempty"`
	TemperatureMax  *float64 `json:"temperature_max,omitempty"`
	TopPMin         *float64 `json:"top_p_min,omitempty"`
	TopPMax         *float64 `json:"top_p_max,omitempty"`
	AllowSSE        bool     `json:"allow_sse"`
	AllowTools      bool     `json:"allow_tools"`
	AllowMultimodal bool     `json:"allow_multimodal"`
}

// ResolvedValidate is the overlay of global → tenant → token policies.
type ResolvedValidate struct {
	MaxTokensLimit  *int64
	TemperatureMin  *float64
	TemperatureMax  *float64
	TopPMin         *float64
	TopPMax         *float64
	AllowSSE        bool
	AllowTools      bool
	AllowMultimodal bool
}

// RateLimitRule is an enabled threshold pushed into the gateway snapshot.
// ScopeID is 0 for global and api. PublicModel is the model or API path.
// Empty Algo means fixed window. Empty Action means deny.
type RateLimitRule struct {
	Scope       string `json:"scope"`
	ScopeID     int64  `json:"scope_id"`
	Metric      string `json:"metric"`
	Threshold   int64  `json:"threshold"`
	PublicModel string `json:"public_model,omitempty"`
	Algo        string `json:"algo,omitempty"`
	Action      string `json:"action,omitempty"`
	DegradeTo   string `json:"degrade_to,omitempty"`
	Window      int    `json:"window,omitempty"`
	MaxWaitMs   int    `json:"max_wait_ms,omitempty"`
	Priority    int    `json:"priority,omitempty"`
}

// QuotaRule is an enabled monthly request-count cap. 0 / missing = unlimited.
type QuotaRule struct {
	Scope      string `json:"scope"`
	ScopeID    int64  `json:"scope_id"`
	Period     string `json:"period"`
	LimitValue int64  `json:"limit_value"`
}

// ChannelMeta is an enabled channel used by the health prober.
// Credential is filled in gateway memory and is not part of the JSON snapshot.
// CredentialRef is the sealed reference, same as on a route row.
type ChannelMeta struct {
	ID              int64           `json:"id"`
	Name            string          `json:"name"`
	BaseURL         string          `json:"base_url"`
	HealthPath      string          `json:"health_path,omitempty"`
	TimeoutMs       int             `json:"timeout_ms,omitempty"`
	BreakerPolicy   json.RawMessage `json:"breaker_policy,omitempty"`
	ProviderCode    string          `json:"provider_code,omitempty"`
	Adapter         string          `json:"adapter,omitempty"`
	CredentialRef   string          `json:"credential_ref,omitempty"`
	Credential      string          `json:"-"`
	CredentialError string          `json:"-"`
	// Slots are extra sealed credentials. Slot 0 is CredentialRef and is not repeated here.
	// The list is empty unless channel key rotation is on.
	Slots []CredentialSlot `json:"slots,omitempty"`
}

// CredentialSlot is one extra sealed key on a channel. Plaintext stays in gateway memory.
type CredentialSlot struct {
	Slot            int    `json:"slot"`
	CredentialRef   string `json:"credential_ref,omitempty"`
	Credential      string `json:"-"`
	CredentialError string `json:"-"`
}

// RouteTarget is one enabled mapping row joined with its channel.
// Credential is filled by SecretResolver when the snapshot is loaded into memory.
type RouteTarget struct {
	ChannelID     int64             `json:"channel_id"`
	ChannelName   string            `json:"channel_name,omitempty"`
	UpstreamModel string            `json:"upstream_model"`
	BaseURL       string            `json:"base_url"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Credential    string            `json:"-"`
	ExtraHeaders  map[string]string `json:"extra_headers,omitempty"`
	Adapter       string            `json:"adapter,omitempty"`
	Modality      string            `json:"modality,omitempty"`
	Weight        int               `json:"weight"`
	TimeoutMs     int               `json:"timeout_ms,omitempty"`
	BreakerPolicy json.RawMessage   `json:"breaker_policy,omitempty"`
	TenantID      int64             `json:"tenant_id,omitempty"`
	CostCoef      *float64          `json:"cost_coef,omitempty"`
	// Priority is the failover group. Empty is 0. Higher numbers are tried first,
	// and only when the process allows more than one attempt. It is not the rate-limit priority.
	Priority int `json:"priority,omitempty"`
}

// RoutePolicy is one enabled row that can only tighten gateway behavior.
// A nil attempt count or an empty sticky/cache string means that field is inherited.
type RoutePolicy struct {
	Scope            string `json:"scope"`
	TenantID         int64  `json:"tenant_id,omitempty"`
	PublicModel      string `json:"public_model,omitempty"`
	FailoverAttempts *int   `json:"failover_attempts,omitempty"`
	Sticky           string `json:"sticky,omitempty"`
	Cache            string `json:"cache,omitempty"`
}

func (s *Snapshot) Enabled(publicModel string) []RouteTarget {
	if s == nil || s.Routes == nil {
		return nil
	}
	return s.Routes[publicModel]
}

// Visible is the public pool plus this tenant's package.
// Other tenants' rows are not candidates. TenantID 0 sees only the public pool.
func (s *Snapshot) Visible(publicModel string, tenantID int64) []RouteTarget {
	all := s.Enabled(publicModel)
	if len(all) == 0 {
		return nil
	}
	out := make([]RouteTarget, 0, len(all))
	for _, t := range all {
		if t.TenantID <= 0 || (tenantID > 0 && t.TenantID == tenantID) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Snapshot) ModelsOf(tenantID int64) []string {
	if s == nil || tenantID <= 0 {
		return nil
	}
	for _, sc := range s.TenantScopes {
		if sc.TenantID == tenantID {
			return sc.Models
		}
	}
	return nil
}

func (s *Snapshot) TokenModels(tokenID int64) []string {
	if s == nil || tokenID <= 0 {
		return nil
	}
	for _, sc := range s.TokenScopes {
		if sc.TokenID == tokenID {
			return sc.Models
		}
	}
	return nil
}

func (s *Snapshot) IsOffline(publicModel string) bool {
	if s == nil || publicModel == "" {
		return false
	}
	for _, m := range s.OfflineModels {
		if m == publicModel {
			return true
		}
	}
	return false
}

// OfflineFor reports a mapping the caller can see whose channels are all offline.
// Another tenant's private offline row does not make the model offline here.
func (s *Snapshot) OfflineFor(publicModel string, tenantID int64) bool {
	if s.IsOffline(publicModel) {
		return true
	}
	if s == nil || tenantID <= 0 {
		return false
	}
	for _, sc := range s.OfflineTenants {
		if sc.TenantID != tenantID {
			continue
		}
		for _, m := range sc.Models {
			if m == publicModel {
				return true
			}
		}
	}
	return false
}

func (s *Snapshot) ModelAuthorized(tenantID, tokenID int64, publicModel string) bool {
	if !containsOrEmpty(s.ModelsOf(tenantID), publicModel) {
		return false
	}
	return containsOrEmpty(s.TokenModels(tokenID), publicModel)
}

func containsOrEmpty(list []string, model string) bool {
	if len(list) == 0 {
		return true
	}
	for _, m := range list {
		if m == model {
			return true
		}
	}
	return false
}

func (s *Snapshot) ResolveValidate(tenantID, tokenID int64) ResolvedValidate {
	out := ResolvedValidate{AllowSSE: true, AllowTools: true, AllowMultimodal: true}
	if s == nil {
		return out
	}
	apply := func(scope string, id int64) {
		for _, p := range s.ValidatePolicies {
			if p.Scope == scope && p.ScopeID == id {
				mergeValidate(&out, p)
			}
		}
	}
	apply("global", 0)
	if tenantID > 0 {
		apply("tenant", tenantID)
	}
	if tokenID > 0 {
		apply("token", tokenID)
	}
	return out
}

func mergeValidate(dst *ResolvedValidate, p ValidatePolicy) {
	if p.MaxTokensLimit != nil {
		dst.MaxTokensLimit = p.MaxTokensLimit
	}
	if p.TemperatureMin != nil {
		dst.TemperatureMin = p.TemperatureMin
	}
	if p.TemperatureMax != nil {
		dst.TemperatureMax = p.TemperatureMax
	}
	if p.TopPMin != nil {
		dst.TopPMin = p.TopPMin
	}
	if p.TopPMax != nil {
		dst.TopPMax = p.TopPMax
	}
	dst.AllowSSE = p.AllowSSE
	dst.AllowTools = p.AllowTools
	dst.AllowMultimodal = p.AllowMultimodal
}

// SafetyRule is an enabled content-safety rule pushed into the snapshot.
type SafetyRule struct {
	ID          int64           `json:"id"`
	Scope       string          `json:"scope"`
	ScopeID     int64           `json:"scope_id"`
	PublicModel string          `json:"public_model,omitempty"`
	Kind        string          `json:"kind"`
	Action      string          `json:"action"`
	CheckOutput bool            `json:"check_output"`
	Extra       json.RawMessage `json:"extra,omitempty"`
}

// SafetyWord is an enabled word from an enabled wordlist.
type SafetyWord struct {
	ListID int64  `json:"list_id"`
	Word   string `json:"word"`
}

func Empty() Snapshot {
	return Snapshot{
		Version:          "0",
		Routes:           map[string][]RouteTarget{},
		RateLimits:       []RateLimitRule{},
		Quotas:           []QuotaRule{},
		TenantScopes:     []TenantScope{},
		TokenScopes:      []TokenScope{},
		OfflineModels:    []string{},
		OfflineTenants:   []OfflineTenant{},
		ValidatePolicies: []ValidatePolicy{},
		SafetyRules:      []SafetyRule{},
		SafetyWords:      []SafetyWord{},
		RoutePolicies:    []RoutePolicy{},
	}
}
