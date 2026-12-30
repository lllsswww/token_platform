package ai

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"token_system/internal/store"
)

func (s *Service) IndexDocument(ctx context.Context, docID int64) error {
	if err := s.ready(); err != nil {
		return err
	}
	doc, err := s.Store.GetKBDocument(docID)
	if err != nil {
		return err
	}
	kb, err := s.Store.GetKnowledgeBase(doc.KBID)
	if err != nil {
		return err
	}
	_ = s.Store.UpdateKBDocumentIndex(doc.ID, store.IndexBuilding, doc.ChunkCount, "")
	if err := s.indexOne(ctx, kb, doc); err != nil {
		_ = s.Store.UpdateKBDocumentIndex(doc.ID, store.IndexFailed, 0, clip(err.Error(), 500))
		_ = s.Store.RefreshKBCounts(kb.ID)
		return err
	}
	return s.Store.RefreshKBCounts(kb.ID)
}

func (s *Service) indexOne(ctx context.Context, kb store.KnowledgeBase, doc store.KBDocument) error {
	if s.Objects == nil {
		return fmt.Errorf("object store not configured")
	}
	rc, _, err := s.Objects.Get(ctx, doc.ObjectKey)
	if err != nil {
		return err
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, 8<<20))
	if err != nil {
		return err
	}
	text, ok := ExtractText(doc.Filename, doc.ContentType, raw)
	if !ok || strings.TrimSpace(text) == "" {
		return fmt.Errorf("unsupported or empty file; upload .txt / .md")
	}
	parts := SplitText(text, 500, 80)
	if len(parts) == 0 {
		return fmt.Errorf("no text chunks")
	}
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = p.Content
	}
	vecs := s.Embedder.Embed(texts)
	chunks := make([]store.KBChunk, 0, len(parts))
	for i, p := range parts {
		chunks = append(chunks, store.KBChunk{
			CollectionRef: kb.CollectionRef,
			ChunkIndex:    p.Index,
			Content:       p.Content,
			Embedding:     EncodeVector(vecs[i]),
		})
	}
	if err := s.Vectors.ReplaceDocument(doc, kb.CollectionRef, chunks); err != nil {
		return err
	}
	return s.Store.UpdateKBDocumentIndex(doc.ID, store.IndexReady, len(chunks), "")
}

func (s *Service) searchTenant(ctx context.Context, tenantID int64, query string, kbID int64) ([]Hit, error) {
	_ = ctx
	if tenantID <= 0 {
		return nil, fmt.Errorf("tenant is required")
	}
	kbs, err := s.Store.ListKnowledgeBases(tenantID)
	if err != nil {
		return nil, err
	}
	vecs := s.Embedder.Embed([]string{query})
	if len(vecs) == 0 {
		return nil, nil
	}
	var all []Hit
	for _, kb := range kbs {
		if !kbSearchable(kb, kbID) {
			continue
		}
		hits, err := s.Vectors.Search(kb.CollectionRef, vecs[0], 4)
		if err != nil {
			continue
		}
		all = append(all, hits...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	if len(all) > 6 {
		all = all[:6]
	}
	return all, nil
}

func kbSearchable(kb store.KnowledgeBase, kbID int64) bool {
	if kbID > 0 && kb.ID != kbID {
		return false
	}
	return kb.Status == store.KBActive && kb.IndexStatus == store.IndexReady
}
