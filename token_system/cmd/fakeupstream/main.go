package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"time"
	"unicode/utf8"
)

// Local OpenAI-compatible echo endpoint for development.
// This is not an inference engine and must not contain platform business logic.
func main() {
	addr := "127.0.0.1:18080"
	if v := os.Getenv("FAKE_UPSTREAM_ADDR"); v != "" {
		addr = v
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		model, _ := req["model"].(string)
		stream, _ := req["stream"].(bool)
		text := "fake-upstream ok"
		if model != "" {
			text = "fake-upstream ok model=" + model
		}
		promptTokens := tokensOf(raw)
		if promptTokens < 1 {
			promptTokens = 1
		}
		completionTokens := tokensOf([]byte(text))
		if completionTokens < 1 {
			completionTokens = 1
		}
		total := promptTokens + completionTokens
		usage := map[string]int{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      total,
		}
		tools, _ := req["tools"].([]any)
		messages, _ := req["messages"].([]any)
		if len(tools) > 0 && !lastIsTool(messages) {
			name := firstToolName(tools)
			call := map[string]any{
				"id":   "call_fake_1",
				"type": "function",
				"function": map[string]any{
					"name":      name,
					"arguments": toolArgs(name, textOfLastUser(messages)),
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "chatcmpl-fake",
				"object":  "chat.completion",
				"created": time.Now().Unix(),
				"model":   model,
				"choices": []map[string]any{{
					"index": 0,
					"message": map[string]any{
						"role":       "assistant",
						"content":    "",
						"tool_calls": []any{call},
					},
					"finish_reason": "tool_calls",
				}},
				"usage": usage,
			})
			return
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			chunk, _ := json.Marshal(map[string]any{
				"id":      "chatcmpl-fake",
				"object":  "chat.completion.chunk",
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": text}}},
			})
			_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
			fl.Flush()
			end, _ := json.Marshal(map[string]any{
				"id":      "chatcmpl-fake",
				"object":  "chat.completion.chunk",
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
				"usage":   usage,
			})
			_, _ = io.WriteString(w, "data: "+string(end)+"\n\n")
			fl.Flush()
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-fake",
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": text,
				},
				"finish_reason": "stop",
			}},
			"usage": usage,
		})
	})
	mux.HandleFunc("/v1/completions", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		model, _ := req["model"].(string)
		stream, _ := req["stream"].(bool)
		prompt, _ := req["prompt"].(string)
		text := "fake-upstream completion"
		if prompt != "" {
			text = "fake-upstream completion prompt=" + prompt
		}
		promptTokens := tokensOf(raw)
		if promptTokens < 1 {
			promptTokens = 1
		}
		completionTokens := tokensOf([]byte(text))
		if completionTokens < 1 {
			completionTokens = 1
		}
		usage := map[string]int{
			"prompt_tokens":     promptTokens,
			"completion_tokens": completionTokens,
			"total_tokens":      promptTokens + completionTokens,
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			chunk, _ := json.Marshal(map[string]any{
				"id":      "cmpl-fake",
				"object":  "text_completion",
				"choices": []map[string]any{{"index": 0, "text": text}},
			})
			_, _ = io.WriteString(w, "data: "+string(chunk)+"\n\n")
			fl.Flush()
			end, _ := json.Marshal(map[string]any{
				"id":      "cmpl-fake",
				"object":  "text_completion",
				"choices": []map[string]any{{"index": 0, "text": "", "finish_reason": "stop"}},
				"usage":   usage,
			})
			_, _ = io.WriteString(w, "data: "+string(end)+"\n\n")
			fl.Flush()
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "cmpl-fake",
			"object":  "text_completion",
			"created": time.Now().Unix(),
			"model":   model,
			"choices": []map[string]any{{
				"index":         0,
				"text":          text,
				"finish_reason": "stop",
			}},
			"usage": usage,
		})
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(raw, &req)
		model, _ := req["model"].(string)
		promptTokens := tokensOf(raw)
		if promptTokens < 1 {
			promptTokens = 1
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list",
			"data": []map[string]any{{
				"object":    "embedding",
				"embedding": []float64{0.01, 0.02, 0.03},
				"index":     0,
			}},
			"model": model,
			"usage": map[string]int{
				"prompt_tokens":     promptTokens,
				"completion_tokens": 0,
				"total_tokens":      promptTokens,
			},
		})
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	log.Printf("fake upstream listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, mux))
}

func tokensOf(b []byte) int {
	n := utf8.RuneCount(b)
	if n <= 0 {
		return 0
	}
	return (n + 3) / 4
}

func lastIsTool(messages []any) bool {
	if len(messages) == 0 {
		return false
	}
	last, _ := messages[len(messages)-1].(map[string]any)
	role, _ := last["role"].(string)
	return role == "tool"
}

func firstToolName(tools []any) string {
	if len(tools) == 0 {
		return "echo"
	}
	t, _ := tools[0].(map[string]any)
	fn, _ := t["function"].(map[string]any)
	name, _ := fn["name"].(string)
	if name == "" {
		return "echo"
	}
	return name
}

func textOfLastUser(messages []any) string {
	for i := len(messages) - 1; i >= 0; i-- {
		m, _ := messages[i].(map[string]any)
		if m["role"] == "user" {
			s, _ := m["content"].(string)
			return s
		}
	}
	return ""
}

func toolArgs(name, user string) string {
	switch name {
	case "kb_search":
		b, _ := json.Marshal(map[string]any{"query": user})
		return string(b)
	case "echo":
		b, _ := json.Marshal(map[string]any{"text": user})
		return string(b)
	default:
		return "{}"
	}
}
