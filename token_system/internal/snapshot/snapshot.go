package snapshot

// Snapshot is the in-memory config the gateway reads on the hot path.
// Gateway never queries business SQL; it only swaps this structure.
type Snapshot struct {
	Version string                   `json:"version"`
	Routes  map[string][]RouteTarget `json:"routes"`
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
		Version: "0",
		Routes:  map[string][]RouteTarget{},
	}
}
