package inference

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/compute"
)

func computeClient(base string) *compute.Client {
	return compute.NewClient(base)
}

func TestChatRequiresModel(t *testing.T) {
	s := &Server{Backend: "http://127.0.0.1:9/v1"}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"messages":[]}`))
	rec := httptest.NewRecorder()
	s.Mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestChatUnavailableWithoutReplica(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("must not hit backend without a running instance")
	}))
	defer up.Close()
	comp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
	}))
	defer comp.Close()
	s := &Server{
		Backend: up.URL + "/v1",
		Compute: computeClient(comp.URL),
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-gpu","messages":[]}`))
	rec := httptest.NewRecorder()
	s.Mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestChatForwardsWhenReplicaRunning(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-inf","choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer up.Close()
	comp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{{
				"instance_id": "ci-1",
				"model":       "demo-gpu",
				"status":      "running",
				"gpu_count":   1,
			}},
		})
	}))
	defer comp.Close()
	s := &Server{
		Backend: up.URL + "/v1",
		Compute: computeClient(comp.URL),
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-gpu","messages":[]}`))
	rec := httptest.NewRecorder()
	s.Mux().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "chatcmpl-inf") {
		t.Fatalf("body=%s", rec.Body.String())
	}
}

func TestHealthDoesNotMentionAccounts(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	s.Mux().ServeHTTP(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "account") || strings.Contains(body, "balance") || strings.Contains(body, "ledger") {
		t.Fatalf("inference must not expose billing fields: %s", body)
	}
}
