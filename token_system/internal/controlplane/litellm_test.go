package controlplane

import (
	"strings"
	"testing"
)

func TestNormalizeAdapterKeepsLiteLLMAndVolc(t *testing.T) {
	if got := normalizeAdapter("litellm", "https://visual.volcengineapi.com"); got != "litellm" {
		t.Fatalf("explicit litellm: %s", got)
	}
	if got := normalizeAdapter("", "https://visual.volcengineapi.com"); got != "volc_visual" {
		t.Fatalf("volc sniff: %s", got)
	}
	if got := normalizeAdapter("custom", "https://api.example.com/v1"); got != "" {
		t.Fatalf("unknown adapter must stay a direct channel: %s", got)
	}
}

func TestValidateLiteLLMChannel(t *testing.T) {
	if err := validateLiteLLMChannel("", "", 0, "https://api.example.com/v1", 0); err != nil {
		t.Fatal(err)
	}
	if err := validateLiteLLMChannel("litellm", "", 0, "http://litellm.internal/v1", 180000); err == nil {
		t.Fatal("unset base must reject")
	}
	if err := validateLiteLLMChannel("litellm", "http://litellm.internal/v1", 60000, "https://api.anthropic.com/v1", 180000); err == nil {
		t.Fatal("vendor url must reject")
	}
	if err := validateLiteLLMChannel("litellm", "http://litellm.internal/v1", 60000, "http://litellm.internal/v1/", 60000); err == nil {
		t.Fatal("timeout must be greater than the middleware")
	}
	if err := validateLiteLLMChannel("litellm", "http://litellm.internal/v1", 0, "http://litellm.internal/v1", 0); err == nil {
		t.Fatal("zero channel timeout must reject")
	}
	if err := validateLiteLLMChannel("litellm", "http://litellm.internal/v1", 60000, "http://litellm.internal/v1", 180000); err != nil {
		t.Fatal(err)
	}
}

func TestLiteLLMRouteStaysOneVendor(t *testing.T) {
	if err := litellmRouteError("", "gpt-4", "chat", nil); err != nil {
		t.Fatal(err)
	}
	if err := litellmRouteError("litellm", "claude-sonnet", "chat", nil); err == nil {
		t.Fatal("alias needs a vendor prefix")
	}
	if err := litellmRouteError("litellm", "anthropic/claude-sonnet", "image", nil); err == nil {
		t.Fatal("image must stay off the protocol channel")
	}
	if err := litellmRouteError("litellm", "gemini/gemini-2.5-flash", "chat", []string{"anthropic/claude-sonnet"}); err == nil {
		t.Fatal("two vendors on one channel")
	}
	if err := litellmRouteError("litellm", "anthropic/claude-haiku", "embedding", []string{"anthropic/claude-sonnet"}); err != nil {
		t.Fatal(err)
	}
}

func TestProtocolCardsResolveInternalBase(t *testing.T) {
	for _, p := range providerCatalog {
		if p.Protocol == "litellm" {
			t.Fatalf("direct catalog contains %s", p.Code)
		}
	}
	tpl, ok := providerByCode("anthropic")
	if !ok || tpl.BaseURL != "" || tpl.AliasPrefix != "anthropic" {
		t.Fatalf("%+v", tpl)
	}
	got, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "claude", Upstream: "gemini/flash"}})
	if err == nil || !strings.Contains(err.Error(), "anthropic/") {
		t.Fatalf("%v %+v", err, got)
	}
	okModels, err := normalizeProviderModels(tpl, []providerModelIn{{ID: "claude-sonnet", Upstream: "anthropic/claude-sonnet"}})
	if err != nil || okModels[0].Upstream != "anthropic/claude-sonnet" {
		t.Fatalf("%v %+v", err, okModels)
	}
	view, ready := (&Server{LiteLLMBaseURL: "http://litellm.internal/v1", LiteLLMTimeoutMs: 90000}).presentProvider(tpl)
	if !ready || view.BaseURL != "http://litellm.internal/v1" || view.Adapter != "litellm" || view.TimeoutMs <= 90000 {
		t.Fatalf("%+v ready %v", view, ready)
	}
	ch, err := providerChannelFields(view, "", "enabled", "https://api.anthropic.com")
	if err != nil {
		t.Fatal(err)
	}
	if ch.BaseURL != view.BaseURL || ch.Adapter != "litellm" || ch.HealthPath != "" || ch.ProviderCode != "anthropic" {
		t.Fatalf("%+v", ch)
	}
	if _, err := (&Server{}).resolveProvider(tpl); err == nil {
		t.Fatal("missing config must not open a protocol card")
	}
}
