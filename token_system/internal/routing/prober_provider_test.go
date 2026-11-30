package routing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/snapshot"
)

func TestProviderProbeURLKeepsBasePath(t *testing.T) {
	got := ProviderProbeURL("https://api.example.com/v1/", "")
	if got != "https://api.example.com/v1/models" || strings.Contains(got, "//models") {
		t.Fatal(got)
	}
	abs := ProviderProbeURL("https://api.example.com/openai/v1/", "https://api.example.com/v2/models")
	if abs != "https://api.example.com/v2/models" {
		t.Fatal(abs)
	}
}

func TestProbeProviderSendsBearerOnFullModelsPath(t *testing.T) {
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		auth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	book := NewMemoryBook()
	ch := snapshot.ChannelMeta{
		ID: 7, BaseURL: srv.URL + "/v1/", ProviderCode: "deepseek", Credential: "sk-test",
	}
	probeOne(context.Background(), srv.Client(), book, ch, NormalizeProbe(ProbeConfig{Timeout: time.Second, FailThreshold: 3}))
	if path != "/v1/models" {
		t.Fatalf("path %s", path)
	}
	if auth != "Bearer sk-test" {
		t.Fatalf("auth %s", auth)
	}
	p, ok := book.ProbeOf(context.Background(), 7)
	if !ok || !p.OK || strings.Contains(p.URL, "//models") {
		t.Fatalf("%+v", p)
	}
}

func TestProbeCustomHitsHostRootWithoutKey(t *testing.T) {
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	book := NewMemoryBook()
	ch := snapshot.ChannelMeta{ID: 3, BaseURL: srv.URL + "/v1"}
	probeOne(context.Background(), srv.Client(), book, ch, NormalizeProbe(ProbeConfig{Timeout: time.Second, FailThreshold: 3}))
	if path != "/" {
		t.Fatalf("path %s", path)
	}
	if auth != "" {
		t.Fatalf("auth %q", auth)
	}
	p, _ := book.ProbeOf(context.Background(), 3)
	if p.Error != "http 400" || !p.OK {
		t.Fatalf("%+v", p)
	}
}

func TestProbeAdapterSkipsHTTP(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	book := NewMemoryBook()
	ch := snapshot.ChannelMeta{ID: 9, BaseURL: srv.URL, Adapter: "volc_visual", Credential: "sk-test"}
	probeOne(context.Background(), srv.Client(), book, ch, NormalizeProbe(ProbeConfig{Timeout: time.Second, FailThreshold: 3}))
	if called {
		t.Fatal("adapter channel must not be probed over HTTP")
	}
	p, ok := book.ProbeOf(context.Background(), 9)
	if !ok || !p.OK || p.URL != "adapter:volc_visual" || p.ConsecutiveFails != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestProbeLiteLLMUsesModelsAndBearer(t *testing.T) {
	var path, auth, tenant string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.RequestURI()
		auth = r.Header.Get("Authorization")
		tenant = r.Header.Get("X-Tenant-Id")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	book := NewMemoryBook()
	ch := snapshot.ChannelMeta{
		ID: 11, BaseURL: srv.URL + "/v1", Adapter: "litellm", Credential: "hop-key",
	}
	probeOne(context.Background(), srv.Client(), book, ch, NormalizeProbe(ProbeConfig{Timeout: time.Second, FailThreshold: 3}))
	if path != "/v1/models" || auth != "Bearer hop-key" || tenant != "" {
		t.Fatalf("path %s auth %s tenant %s", path, auth, tenant)
	}
	p, ok := book.ProbeOf(context.Background(), 11)
	if !ok || !p.OK || !strings.Contains(p.URL, "/v1/models") {
		t.Fatalf("%+v", p)
	}
}

func TestProbeDecryptFailureIsUnhealthy(t *testing.T) {
	book := NewMemoryBook()
	ch := snapshot.ChannelMeta{
		ID: 4, BaseURL: "https://api.example.com/v1", ProviderCode: "kimi", CredentialError: "解密失败",
	}
	probeOne(context.Background(), http.DefaultClient, book, ch, NormalizeProbe(ProbeConfig{Timeout: time.Second, FailThreshold: 3}))
	p, ok := book.ProbeOf(context.Background(), 4)
	if !ok || p.OK || !strings.Contains(p.Error, "解密失败") {
		t.Fatalf("%+v", p)
	}
}
