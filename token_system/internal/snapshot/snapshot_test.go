package snapshot

import "testing"

func TestModelAuthorizedEmptyMeansUnrestricted(t *testing.T) {
	s := Snapshot{
		TenantScopes: []TenantScope{{TenantID: 2, Models: []string{"demo-model"}}},
		TokenScopes:  []TokenScope{{TokenID: 9, Models: []string{"other"}}},
	}
	if !s.ModelAuthorized(0, 0, "anything") {
		t.Fatal("no scopes must allow")
	}
	if s.ModelAuthorized(2, 0, "other") {
		t.Fatal("tenant list must deny other")
	}
	if s.ModelAuthorized(2, 9, "demo-model") {
		t.Fatal("intersection must deny when token list excludes it")
	}
	s.TokenScopes = nil
	if !s.ModelAuthorized(2, 9, "demo-model") {
		t.Fatal("empty token list must not extra-restrict")
	}
}

func TestResolveValidateOverlay(t *testing.T) {
	limit := int64(10)
	tmax := 0.5
	s := Snapshot{
		ValidatePolicies: []ValidatePolicy{
			{Scope: "global", AllowSSE: true, AllowTools: true, AllowMultimodal: true, MaxTokensLimit: &limit},
			{Scope: "token", ScopeID: 3, AllowSSE: false, AllowTools: true, AllowMultimodal: true, TemperatureMax: &tmax},
		},
	}
	got := s.ResolveValidate(1, 3)
	if got.AllowSSE || got.MaxTokensLimit == nil || *got.MaxTokensLimit != 10 || got.TemperatureMax == nil {
		t.Fatalf("%+v", got)
	}
}
