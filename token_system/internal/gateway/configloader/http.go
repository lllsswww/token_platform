package configloader

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"token_system/internal/secret"
	"token_system/internal/snapshot"
)

type HTTPLoader struct {
	URL      string
	Client   *http.Client
	Resolver secret.Resolver
}

func NewHTTP(url string, resolver secret.Resolver) *HTTPLoader {
	return &HTTPLoader{
		URL: url,
		Client: &http.Client{
			Timeout: 10 * time.Second,
		},
		Resolver: resolver,
	}
}

func (l *HTTPLoader) LoadSnapshot() (snapshot.Snapshot, error) {
	resp, err := l.Client.Get(l.URL)
	if err != nil {
		return snapshot.Snapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return snapshot.Snapshot{}, fmt.Errorf("snapshot http %d", resp.StatusCode)
	}
	var wire snapshot.Snapshot
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return snapshot.Snapshot{}, err
	}
	if wire.Routes == nil {
		wire.Routes = map[string][]snapshot.RouteTarget{}
	}
	if wire.RateLimits == nil {
		wire.RateLimits = []snapshot.RateLimitRule{}
	}
	if wire.Channels == nil {
		wire.Channels = []snapshot.ChannelMeta{}
	}
	if wire.ValidatePolicies == nil {
		wire.ValidatePolicies = []snapshot.ValidatePolicy{}
	}
	if wire.TokenScopes == nil {
		wire.TokenScopes = []snapshot.TokenScope{}
	}
	if wire.OfflineModels == nil {
		wire.OfflineModels = []string{}
	}
	if wire.SafetyRules == nil {
		wire.SafetyRules = []snapshot.SafetyRule{}
	}
	if wire.SafetyWords == nil {
		wire.SafetyWords = []snapshot.SafetyWord{}
	}
	for model, routes := range wire.Routes {
		for i := range routes {
			cred, err := l.Resolver.Resolve(routes[i].CredentialRef)
			if err != nil {
				return snapshot.Snapshot{}, fmt.Errorf("resolve credential for model %s channel %d: %w", model, routes[i].ChannelID, err)
			}
			routes[i].Credential = cred
		}
		wire.Routes[model] = routes
	}
	for i := range wire.Channels {
		ref := wire.Channels[i].CredentialRef
		if ref == "" {
			continue
		}
		cred, err := l.Resolver.Resolve(ref)
		if err != nil {
			log.Printf("channel credential decrypt failed id=%d", wire.Channels[i].ID)
			wire.Channels[i].Credential = ""
			wire.Channels[i].CredentialError = "解密失败"
			continue
		}
		wire.Channels[i].Credential = cred
	}
	for i := range wire.Channels {
		for j := range wire.Channels[i].Slots {
			ref := wire.Channels[i].Slots[j].CredentialRef
			if ref == "" {
				continue
			}
			cred, err := l.Resolver.Resolve(ref)
			if err != nil {
				log.Printf("channel credential decrypt failed id=%d slot=%d", wire.Channels[i].ID, wire.Channels[i].Slots[j].Slot)
				wire.Channels[i].Slots[j].Credential = ""
				wire.Channels[i].Slots[j].CredentialError = "解密失败"
				continue
			}
			wire.Channels[i].Slots[j].Credential = cred
		}
	}
	return wire, nil
}
