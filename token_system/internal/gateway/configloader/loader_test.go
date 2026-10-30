package configloader

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/snapshot"
)

type mapResolver struct {
	ok  map[string]string
	bad map[string]bool
}

func (r mapResolver) Resolve(ref string) (string, error) {
	if r.bad[ref] {
		return "", fmt.Errorf("credential_ref decrypt: boom")
	}
	v, ok := r.ok[ref]
	if !ok {
		return "", fmt.Errorf("missing")
	}
	return v, nil
}

func TestChannelDecryptFailureKeepsSnapshot(t *testing.T) {
	body, err := json.Marshal(snapshot.Snapshot{
		Version: "1",
		Routes: map[string][]snapshot.RouteTarget{
			"m": {{ChannelID: 2, CredentialRef: "enc:route"}},
		},
		Channels: []snapshot.ChannelMeta{
			{ID: 1, ProviderCode: "kimi", BaseURL: "https://api.moonshot.cn/v1", CredentialRef: "enc:bad"},
			{ID: 2, ProviderCode: "deepseek", BaseURL: "https://api.deepseek.com/v1", CredentialRef: "enc:route", Credential: "plaintext-channel-key"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	loader := NewHTTP(srv.URL, mapResolver{
		ok:  map[string]string{"enc:route": "route-secret-value"},
		bad: map[string]bool{"enc:bad": true},
	})
	got, err := loader.LoadSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got.Routes["m"][0].Credential != "route-secret-value" {
		t.Fatalf("route cred %+v", got.Routes["m"][0])
	}
	var bad snapshot.ChannelMeta
	for _, ch := range got.Channels {
		if ch.ID == 1 {
			bad = ch
		}
		raw, err := json.Marshal(ch)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "route-secret-value") || strings.Contains(string(raw), "plaintext-channel-key") {
			t.Fatalf("secret leaked %s", raw)
		}
	}
	if bad.Credential != "" || bad.CredentialError != "解密失败" {
		t.Fatalf("%+v", bad)
	}
	if got.Channels[1].Credential != "route-secret-value" {
		t.Fatalf("channel cred not loaded: %+v", got.Channels[1])
	}
}

func TestRouteDecryptFailureStillAbortsSnapshot(t *testing.T) {
	body, _ := json.Marshal(snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"m": {{ChannelID: 1, CredentialRef: "enc:bad"}},
		},
		Channels: []snapshot.ChannelMeta{{ID: 1, CredentialRef: "enc:ok"}},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	loader := NewHTTP(srv.URL, mapResolver{ok: map[string]string{"enc:ok": "fine"}, bad: map[string]bool{"enc:bad": true}})
	if _, err := loader.LoadSnapshot(); err == nil {
		t.Fatal("route decrypt failure must fail the snapshot")
	}
}
