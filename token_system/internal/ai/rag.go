package ai

import (
	"context"
	"fmt"
	"strings"
	"time"

	"token_system/internal/httperr"
	"token_system/internal/observe"
	"token_system/internal/store"
)

type Citation struct {
	ID         string  `json:"id"`
	DocumentID int64   `json:"document_id"`
	ChunkID    int64   `json:"chunk_id"`
	ChunkIndex int     `json:"chunk_index"`
	Snippet    string  `json:"snippet"`
	Score      float32 `json:"score"`
}

type RAGResult struct {
	Content   string     `json:"content"`
	Citations []Citation `json:"citations"`
	Usage     ChatUsage  `json:"usage"`
	Steps     int        `json:"step_count"`
}

func (s *Service) AnswerRAG(ctx context.Context, parentID string, tenantID int64, kb store.KnowledgeBase, question, chatModel, studioID string) (RAGResult, error) {
	if err := s.ready(); err != nil {
		return RAGResult{}, err
	}
	if kb.IndexStatus != store.IndexReady || kb.ChunkCount == 0 {
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "knowledge base index is not ready"}
	}
	var steps []observe.Step
	flush := func() { s.recordSteps(ctx, parentID, steps) }
	retrieveStarted := time.Now()
	vecs := s.Embedder.Embed([]string{question})
	if len(vecs) == 0 {
		steps = append(steps, s.retrieveStep(parentID, tenantID, studioID, 1, retrieveStarted, "error", 0, nil))
		flush()
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "failed to embed query"}
	}
	hits, err := s.Vectors.Search(kb.CollectionRef, vecs[0], 4)
	if err != nil {
		steps = append(steps, s.retrieveStep(parentID, tenantID, studioID, 1, retrieveStarted, "error", 0, nil))
		flush()
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "retrieve failed"}
	}
	if len(hits) == 0 {
		steps = append(steps, s.retrieveStep(parentID, tenantID, studioID, 1, retrieveStarted, "error", 0, nil))
		flush()
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "no indexed chunks"}
	}
	cites := make([]Citation, 0, len(hits))
	var ctxb strings.Builder
	for i, h := range hits {
		id := fmt.Sprintf("c%d", i+1)
		snip := h.Content
		if len([]rune(snip)) > 240 {
			snip = string([]rune(snip)[:240]) + "…"
		}
		cites = append(cites, Citation{
			ID: id, DocumentID: h.DocumentID, ChunkID: h.ChunkID, ChunkIndex: h.ChunkIndex, Snippet: snip, Score: h.Score,
		})
		fmt.Fprintf(&ctxb, "[%s] %s\n", id, h.Content)
	}
	ids := make([]string, 0, len(cites))
	for _, cite := range cites {
		ids = append(ids, cite.ID)
	}
	steps = append(steps, s.retrieveStep(parentID, tenantID, studioID, 1, retrieveStarted, "ok", len(hits), ids))
	flush()
	sys := ragSystemPrompt(kb)
	user := "问题：" + question + "\n\n片段：\n" + ctxb.String()
	model := s.resolveChatModel(chatModel)
	genStarted := time.Now()
	resp, err := s.Gateway.Chat(ctx, parentID, ChatRequest{
		Model: model,
		Messages: []Message{
			{Role: "system", Content: sys},
			{Role: "user", Content: user},
		},
	})
	if err != nil {
		steps = append(steps, s.generationStep(parentID, tenantID, studioID, 2, genStarted, "error", model, kb.PromptVersionID, resp, ""))
		flush()
		return RAGResult{}, err
	}
	content := FirstContent(resp)
	steps = append(steps, s.generationStep(parentID, tenantID, studioID, 2, genStarted, "ok", model, kb.PromptVersionID, resp, clip(content, 240)))
	flush()
	return RAGResult{
		Content:   content,
		Citations: cites,
		Usage:     resp.Usage,
		Steps:     1,
	}, nil
}

func (s *Service) retrieveStep(parent string, tenantID int64, studio string, index int, started time.Time, status string, hits int, ids []string) observe.Step {
	st := s.stepBase(parent, tenantID, studio, index, observe.StepRetrieve)
	st.DurationMS = time.Since(started).Milliseconds()
	st.Status = status
	st.HitCount = hits
	st.CitationIDs = ids
	return st
}

func (s *Service) generationStep(parent string, tenantID int64, studio string, index int, started time.Time, status, model string, promptVersion int64, resp ChatResponse, summary string) observe.Step {
	st := s.stepBase(parent, tenantID, studio, index, observe.StepGeneration)
	st.DurationMS = time.Since(started).Milliseconds()
	st.Status = status
	if strings.TrimSpace(resp.Model) != "" {
		st.Model = strings.TrimSpace(resp.Model)
	} else {
		st.Model = model
	}
	st.Tokens = resp.Usage.TotalTokens
	st.ChannelID = resp.ChannelID
	st.RequestID = resp.RequestID
	st.PromptVersionID = promptVersion
	st.Summary = summary
	return st
}

const defaultRAGSystemPrompt = "你是知识库问答助手。只根据给定片段回答，并在句末用 [c1] 这种编号引用。不要编造片段里没有的事实。"

func ragSystemPrompt(kb store.KnowledgeBase) string {
	if s := strings.TrimSpace(kb.SystemPrompt); s != "" {
		return s
	}
	return defaultRAGSystemPrompt
}

func (s *Service) resolveChatModel(override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if s != nil && strings.TrimSpace(s.ChatModel) != "" {
		return strings.TrimSpace(s.ChatModel)
	}
	return "demo-gpu"
}
