package snapshot

// Snapshot is the in-memory config the gateway reads on the hot path.
// Gateway never queries business SQL; it only swaps this structure.
type Snapshot struct {
	Version      string                   `json:"version"`
	Routes       map[string][]RouteTarget `json:"routes"`
	RateLimits   []RateLimitRule          `json:"rate_limits"`
	Quotas       []QuotaRule              `json:"quotas"`
	LimitCombine string                   `json:"limit_combine,omitempty"`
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

// RouteTarget is one enabled mapping row joined with its channel.
// Credential is filled by SecretResolver when the snapshot is loaded into memory.
type RouteTarget struct {
	ChannelID     int64             `json:"channel_id"`
	UpstreamModel string            `json:"upstream_model"`
	BaseURL       string            `json:"base_url"`
	CredentialRef string            `json:"credential_ref,omitempty"`
	Credential    string            `json:"-"`
	ExtraHeaders  map[string]string `json:"extra_headers,omitempty"`
	ChannelType   string            `json:"channel_type"`
}

func (s *Snapshot) Enabled(publicModel string) []RouteTarget {
	if s == nil || s.Routes == nil {
		return nil
	}
	return s.Routes[publicModel]
}

func Empty() Snapshot {
	return Snapshot{
		Version:    "0",
		Routes:     map[string][]RouteTarget{},
		RateLimits: []RateLimitRule{},
		Quotas:     []QuotaRule{},
	}
}
