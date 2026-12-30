package ai

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/httperr"
)

type HTTPAPI struct {
	Svc *Service
}

func (a *HTTPAPI) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", a.health)
	mux.HandleFunc("/v1/chat/completions", a.chat)
	mux.HandleFunc("/internal/v1/index", a.index)
	return mux
}

func (a *HTTPAPI) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ready": true})
}

func (a *HTTPAPI) index(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "POST only", "")
		return
	}
	var in struct {
		DocumentID int64 `json:"document_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil || in.DocumentID <= 0 {
		writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "document_id required", "")
		return
	}
	if err := a.Svc.IndexDocument(r.Context(), in.DocumentID); err != nil {
		writeErr(w, http.StatusInternalServerError, "INDEX_FAILED", err.Error(), "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "document_id": in.DocumentID})
}

func (a *HTTPAPI) chat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "POST only", "")
		return
	}
	if err := a.Svc.ready(); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "AI_UNAVAILABLE", err.Error(), "")
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	var req struct {
		Model           string `json:"model"`
		GenerationModel string `json:"generation_model"`
		KnowledgeBaseID int64  `json:"knowledge_base_id"`
		Stream          bool   `json:"stream"`
		Messages        []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || strings.TrimSpace(req.Model) == "" {
		writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "model required", "")
		return
	}
	question := lastUser(req.Messages)
	if question == "" {
		writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "user message required", "")
		return
	}
	tenantID, _ := strconv.ParseInt(strings.TrimSpace(r.Header.Get("X-Tenant-Id")), 10, 64)
	parentID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
	if parentID == "" {
		parentID = strings.TrimSpace(r.Header.Get("X-Parent-Request-Id"))
	}
	studioID := strings.TrimSpace(r.Header.Get("X-Studio-Conversation-Id"))
	ctx := r.Context()
	chatModel := strings.TrimSpace(req.GenerationModel)
	if tenantID <= 0 {
		writeErr(w, http.StatusBadRequest, httperr.CodeInvalidRequest, "X-Tenant-Id is required", parentID)
		return
	}

	if req.KnowledgeBaseID > 0 {
		kb, err := a.Svc.Store.GetActiveKnowledgeBase(req.KnowledgeBaseID, tenantID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeErr(w, http.StatusNotFound, httperr.CodeModelNotFound, "knowledge base not found", parentID)
				return
			}
			writeErr(w, http.StatusInternalServerError, "AI_UNAVAILABLE", err.Error(), parentID)
			return
		}
		out, runErr := a.Svc.AnswerRAG(ctx, parentID, tenantID, kb, question, chatModel, studioID)
		a.writeChat(w, req.Model, req.Stream, parentID, out.Content, out.Citations, out.Usage, out.Steps, 0, nil, runErr)
		return
	}

	agent, err := a.Svc.Store.GetAgentDefByModel(tenantID, req.Model)
	if err == nil {
		out, runErr := a.Svc.RunAgent(ctx, parentID, tenantID, agent, question, studioID)
		a.writeChat(w, req.Model, req.Stream, parentID, out.Content, nil, out.Usage, out.Steps, out.ToolCallCount, out.Trace, runErr)
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, "AI_UNAVAILABLE", err.Error(), parentID)
		return
	}
	kb, err := a.Svc.Store.GetKnowledgeBaseByModel(tenantID, req.Model)
	if err == nil {
		out, runErr := a.Svc.AnswerRAG(ctx, parentID, tenantID, kb, question, chatModel, studioID)
		a.writeChat(w, req.Model, req.Stream, parentID, out.Content, out.Citations, out.Usage, out.Steps, 0, nil, runErr)
		return
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, "AI_UNAVAILABLE", err.Error(), parentID)
		return
	}
	writeErr(w, http.StatusNotFound, httperr.CodeModelNotFound, "no RAG knowledge base or Agent for this model", parentID)
}

func (a *HTTPAPI) writeChat(w http.ResponseWriter, model string, stream bool, rid, content string, cites []Citation, usage ChatUsage, steps, tools int, trace []AgentStep, err error) {
	if err != nil {
		if pe, ok := asPlatform(err); ok {
			writeErr(w, pe.status, pe.code, pe.msg, rid)
			return
		}
		writeErr(w, http.StatusBadGateway, "BAD_GATEWAY", err.Error(), rid)
		return
	}
	payload := map[string]any{
		"id":      "chatcmpl-ai",
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []map[string]any{{
			"index": 0,
			"message": map[string]any{
				"role":    "assistant",
				"content": content,
			},
			"finish_reason": "stop",
		}},
		"usage": map[string]int64{
			"prompt_tokens":     usage.PromptTokens,
			"completion_tokens": usage.CompletionTokens,
			"total_tokens":      usage.TotalTokens,
		},
		"step_count":      steps,
		"tool_call_count": tools,
	}
	if len(cites) > 0 {
		payload["citations"] = cites
	}
	if len(trace) > 0 {
		payload["trace"] = trace
	}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{
			"id":      "chatcmpl-ai",
			"object":  "chat.completion.chunk",
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": content}}},
		})
		_, _ = w.Write([]byte("data: " + string(chunk) + "\n\n"))
		end, _ := json.Marshal(map[string]any{
			"id":              "chatcmpl-ai",
			"object":          "chat.completion.chunk",
			"choices":         []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			"usage":           payload["usage"],
			"citations":       cites,
			"step_count":      steps,
			"tool_call_count": tools,
			"trace":           trace,
		})
		_, _ = w.Write([]byte("data: " + string(end) + "\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func lastUser(msgs []struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if strings.EqualFold(msgs[i].Role, "user") && strings.TrimSpace(msgs[i].Content) != "" {
			return strings.TrimSpace(msgs[i].Content)
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg, rid string) {
	writeJSON(w, status, httperr.Body{Error: httperr.ErrorBody{Code: code, Message: msg, RequestID: rid}})
}
