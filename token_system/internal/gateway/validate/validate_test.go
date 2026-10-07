package validate

import (
	"testing"

	"token_system/internal/httperr"
	"token_system/internal/snapshot"
)

func TestCheckInvalidJSONAndMissingModel(t *testing.T) {
	c := Default()
	snap := snapshot.Empty()
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{`)})
	if got.Code != httperr.CodeInvalidRequest {
		t.Fatalf("%+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{"messages":[]}`)})
	if got.Code != httperr.CodeInvalidRequest {
		t.Fatalf("%+v", got)
	}
}

func TestCheckMappingBeforeAuthorization(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1, UpstreamModel: "inner"}},
		},
		TenantScopes: []snapshot.TenantScope{{TenantID: 2, Models: []string{"demo-model"}}},
	}
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", TenantID: 2, Body: []byte(`{"model":"missing","messages":[]}`)})
	if got.Code != httperr.CodeModelNotFound {
		t.Fatalf("unknown model must stay MODEL_NOT_FOUND, got %+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", TenantID: 2, Body: []byte(`{"model":"demo-model","messages":[]}`)})
	if !got.OK() || got.Model != "demo-model" {
		t.Fatalf("%+v", got)
	}
}

func TestOtherTenantChannelIsModelNotFound(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"private-model": {{ChannelID: 9, TenantID: 8}},
			"demo-model":    {{ChannelID: 1, TenantID: 0}, {ChannelID: 9, TenantID: 8}},
		},
	}
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", TenantID: 2, Body: []byte(`{"model":"private-model","messages":[]}`)})
	if got.Code != httperr.CodeModelNotFound {
		t.Fatalf("foreign package must be MODEL_NOT_FOUND, got %+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", TenantID: 8, Body: []byte(`{"model":"private-model","messages":[]}`)})
	if !got.OK() {
		t.Fatalf("owner must see the package, got %+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", TenantID: 2, Body: []byte(`{"model":"demo-model","messages":[]}`)})
	if !got.OK() {
		t.Fatalf("public mapping stays visible, got %+v", got)
	}
}

func TestCheckTokenScope(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{ChannelID: 1}},
			"other":      {{ChannelID: 1}},
		},
		TokenScopes: []snapshot.TokenScope{{TokenID: 9, Models: []string{"demo-model"}}},
	}
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", TokenID: 9, Body: []byte(`{"model":"other","messages":[]}`)})
	if got.Code != httperr.CodeModelNotAuthorized {
		t.Fatalf("%+v", got)
	}
}

func TestCheckOfflineAfterAuth(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{
		OfflineModels: []string{"old-model"},
		TokenScopes:   []snapshot.TokenScope{{TokenID: 1, Models: []string{"demo-model"}}},
	}
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", TokenID: 1, Body: []byte(`{"model":"old-model","messages":[]}`)})
	if got.Code != httperr.CodeModelNotAuthorized {
		t.Fatalf("unauthorized offline model: %+v", got)
	}
	snap.TokenScopes = nil
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{"model":"old-model","messages":[]}`)})
	if got.Code != httperr.CodeModelOffline {
		t.Fatalf("%+v", got)
	}
}

func TestCheckRangeAndFlags(t *testing.T) {
	c := Default()
	limit := int64(16)
	tmax := 1.0
	snap := snapshot.Snapshot{
		Routes: map[string][]snapshot.RouteTarget{"demo-model": {{ChannelID: 1}}},
		ValidatePolicies: []snapshot.ValidatePolicy{{
			Scope:           "global",
			MaxTokensLimit:  &limit,
			TemperatureMax:  &tmax,
			AllowSSE:        false,
			AllowTools:      false,
			AllowMultimodal: false,
		}},
	}
	got := c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{"model":"demo-model","messages":[],"max_tokens":32}`)})
	if got.Code != httperr.CodeValidationError {
		t.Fatalf("max_tokens: %+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{"model":"demo-model","messages":[],"stream":true}`)})
	if got.Code != httperr.CodeValidationError {
		t.Fatalf("sse: %+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/chat/completions", Body: []byte(`{"model":"demo-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"x"}}]}]}`)})
	if got.Code != httperr.CodeValidationError {
		t.Fatalf("multimodal: %+v", got)
	}
}

func TestCheckEmbeddingsRejectStream(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{Routes: map[string][]snapshot.RouteTarget{"emb": {{ChannelID: 1}}}}
	got := c.Check(&snap, Request{Path: "/v1/embeddings", Body: []byte(`{"model":"emb","input":"hi","stream":true}`)})
	if got.Code != httperr.CodeInvalidRequest {
		t.Fatalf("%+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/embeddings", Body: []byte(`{"model":"emb","input":"hi"}`)})
	if !got.OK() {
		t.Fatalf("%+v", got)
	}
}

func TestCheckCompletionsRequirePrompt(t *testing.T) {
	c := Default()
	snap := snapshot.Snapshot{Routes: map[string][]snapshot.RouteTarget{"demo-model": {{ChannelID: 1}}}}
	got := c.Check(&snap, Request{Path: "/v1/completions", Body: []byte(`{"model":"demo-model","messages":[]}`)})
	if got.Code != httperr.CodeInvalidRequest {
		t.Fatalf("%+v", got)
	}
	got = c.Check(&snap, Request{Path: "/v1/completions", Body: []byte(`{"model":"demo-model","prompt":"hi"}`)})
	if !got.OK() {
		t.Fatalf("%+v", got)
	}
}
