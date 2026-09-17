package snapshot

import "encoding/json"

// Snapshot is the in-memory config the gateway reads on the hot path.
// Gateway never queries business SQL; it only swaps this structure.
type Snapshot struct {
	Version       string                   `json:"version"`
	Routes        map[string][]RouteTarget `json:"routes"`
	RateLimits    []RateLimitRule          `json:"rate_limits"`
	Quotas        []QuotaRule              `json:"quotas"`
	LimitCombine  string                   `json:"limit_combine,omitempty"`
	RouteSelector string                   `json:"route_selector,omitempty"`
	Channels      []ChannelMeta            `json:"channels,omitempty"`
	TenantScopes  []TenantScope            `json:"tenant_scopes,omitempty"`
}

// TenantScope is written after provisioning. Empty Models means no extra restriction.
type TenantScope struct {
	TenantID int64    `json:"tenant_id"`
	Models   []string `json:"models,omitempty"`
}

// RateLimitRule is an enabled threshold. ScopeID is 0 for global.
type RateLimitRule struct {
	Scope     string `json:"scope"`
	ScopeID   int64  `json:"scope_id"`
	Metric    string `json:"metric"`
	Threshold int64  `json:"threshold"`
}

// QuotaRule is an enabled monthly request-count cap. 0 / missing = unlimited.
type QuotaRule struct {
	Scope      string `json:"scope"`
	ScopeID    int64  `json:"scope_id"`
	Period     string `json:"period"`
	LimitValue int64  `json:"limit_value"`
}

// ChannelMeta is an enabled channel used by the health prober.
// It does not carry credentials.
type ChannelMeta struct {
	ID            int64           `json:"id"`
	Name          string          `json:"name"`
	BaseURL       string          `json:"base_url"`
	HealthPath    string          `json:"health_path,omitempty"`
	TimeoutMs     int             `json:"timeout_ms,omitempty"`
	BreakerPolicy json.RawMessage `json:"breaker_policy,omitempty"`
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
	ChannelType   string            `json:"channel_type"`
	Weight        int               `json:"weight"`
	TimeoutMs     int               `json:"timeout_ms,omitempty"`
	BreakerPolicy json.RawMessage   `json:"breaker_policy,omitempty"`
}

func (s *Snapshot) Enabled(publicModel string) []RouteTarget {
	if s == nil || s.Routes == nil {
		return nil
	}
	return s.Routes[publicModel]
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

func Empty() Snapshot {
	return Snapshot{
		Version:    "0",
		Routes:     map[string][]RouteTarget{},
		RateLimits: []RateLimitRule{},
		Quotas:     []QuotaRule{},
	}
}
