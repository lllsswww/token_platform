package ai

import (
	"context"
	"fmt"
	"strings"

	"token_system/internal/httperr"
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

func (s *Service) AnswerRAG(ctx context.Context, parentID string, tenantID int64, kb store.KnowledgeBase, question, chatModel string) (RAGResult, error) {
	if err := s.ready(); err != nil {
		return RAGResult{}, err
	}
	if kb.IndexStatus != store.IndexReady || kb.ChunkCount == 0 {
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "knowledge base index is not ready"}
	}
	vecs := s.Embedder.Embed([]string{question})
	if len(vecs) == 0 {
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "failed to embed query"}
	}
	hits, err := s.Vectors.Search(kb.CollectionRef, vecs[0], 4)
	if err != nil {
		return RAGResult{}, platformError{status: 503, code: httperr.CodeKnowledgeBaseUnavailable, msg: "retrieve failed"}
	}
	if len(hits) == 0 {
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
	sys := ragSystemPrompt(kb)
	user := "问题：" + question + "\n\n片段：\n" + ctxb.String()
	resp, err := s.Gateway.Chat(ctx, parentID, ChatRequest{
		Model: s.resolveChatModel(chatModel),
		Messages: []Message{
			{Role: "system", Content: sys},
			{Role: "user", Content: user},
		},
	})
	if err != nil {
		return RAGResult{}, err
	}
	return RAGResult{
		Content:   FirstContent(resp),
		Citations: cites,
		Usage:     resp.Usage,
		Steps:     1,
	}, nil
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
