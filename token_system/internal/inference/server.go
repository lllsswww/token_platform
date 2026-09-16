package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"token_system/internal/compute"
	"token_system/internal/store"
)

// Server is an OpenAI-compatible inference entry. No tenant, balance, or billing.
type Server struct {
	Backend string
	Compute *compute.Client
	Client  *http.Client
	Timeout time.Duration
}

func (s *Server) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.health)
	mux.HandleFunc("/v1/models", s.models)
	mux.HandleFunc("/v1/chat/completions", s.chat)
	return mux
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ready := true
	origin := backendOrigin(s.Backend)
	if origin != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/healthz", nil)
		if err != nil {
			ready = false
		} else {
			res, err := s.http().Do(req)
			if err != nil || (res != nil && res.StatusCode >= 500) {
				ready = false
			}
			if res != nil {
				_ = res.Body.Close()
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ready": ready})
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	items := []map[string]any{}
	if s.Compute != nil {
		list, err := s.Compute.ListInstances(r.Context(), "", store.InstRunning)
		if err == nil {
			for _, in := range list {
				items = append(items, map[string]any{
					"id":       in.Model,
					"object":   "model",
					"owned_by": "self-hosted",
				})
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"object": "list", "data": items})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid body"}})
		return
	}
	var req map[string]any
	_ = json.Unmarshal(raw, &req)
	model, _ := req["model"].(string)
	model = strings.TrimSpace(model)
	if model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "model is required"}})
		return
	}
	if s.Compute != nil {
		if _, err := s.Compute.FindRunning(r.Context(), model); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]any{"message": "no running replica for model " + model},
			})
			return
		}
	}
	backend := strings.TrimRight(s.Backend, "/")
	if backend == "" {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"message": "inference backend not configured"}})
		return
	}
	upURL := backend + "/chat/completions"
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout())
	defer cancel()
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upURL, bytes.NewReader(raw))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"message": "failed to build backend request"}})
		return
	}
	upReq.Header.Set("Content-Type", "application/json")
	if ct := r.Header.Get("Content-Type"); ct != "" {
		upReq.Header.Set("Content-Type", ct)
	}
	res, err := s.http().Do(upReq)
	if err != nil {
		log.Printf("inference backend: %v", err)
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": map[string]any{"message": "backend unavailable"}})
		return
	}
	defer res.Body.Close()
	for k, vs := range res.Header {
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

func (s *Server) http() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return http.DefaultClient
}

func (s *Server) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return 120 * time.Second
}

func backendOrigin(backend string) string {
	u := strings.TrimRight(strings.TrimSpace(backend), "/")
	if u == "" {
		return ""
	}
	if i := strings.LastIndex(u, "/v1"); i > 0 {
		return u[:i]
	}
	return u
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
