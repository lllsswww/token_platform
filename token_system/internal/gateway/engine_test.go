package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestChatCompletionsModelNotFound(t *testing.T) {
	h := holder.New()
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"missing","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "MODEL_NOT_FOUND") {
		t.Fatalf("body=%s", w.Body.String())
	}
	if w.Header().Get("X-Request-Id") == "" {
		t.Fatal("missing X-Request-Id")
	}
}

func TestChatCompletionsForwardsAndRewritesModel(t *testing.T) {
	var gotAuth, gotModel, gotPath, gotChannel string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotChannel = r.Header.Get("X-Target-Channel")
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		gotModel, _ = m["model"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","choices":[{"message":{"role":"assistant","content":"pong"}}]}`))
	}))
	defer up.Close()

	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "t1",
		Routes: map[string][]snapshot.RouteTarget{
			"demo-model": {{
				ChannelID:     7,
				UpstreamModel: "inner-model",
				BaseURL:       up.URL + "/v1",
				Credential:    "sk-up",
				ChannelType:   "openai_compat",
			}},
		},
	})
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"demo-model","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Fatalf("path=%s", gotPath)
	}
	if gotAuth != "Bearer sk-up" {
		t.Fatalf("auth=%s", gotAuth)
	}
	if gotModel != "inner-model" {
		t.Fatalf("model=%s", gotModel)
	}
	if gotChannel != "7" || w.Header().Get("X-Target-Channel") != "7" {
		t.Fatalf("channel up=%s resp=%s", gotChannel, w.Header().Get("X-Target-Channel"))
	}
	if !strings.Contains(w.Body.String(), "pong") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

func TestChatCompletionsSSEPassthrough(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n")
		fl.Flush()
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer up.Close()

	h := holder.New()
	h.Swap(snapshot.Snapshot{
		Version: "t2",
		Routes: map[string][]snapshot.RouteTarget{
			"sse": {{
				ChannelID:     1,
				UpstreamModel: "sse",
				BaseURL:       up.URL + "/v1",
				Credential:    "x",
				ChannelType:   "openai_compat",
			}},
		},
	})
	r := NewEngine(h, routepicker.FirstEnabled{}, forward.New(5*time.Second))
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"sse","stream":true}`))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "data: [DONE]") {
		t.Fatalf("body=%s", w.Body.String())
	}
}
