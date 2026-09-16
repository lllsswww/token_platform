package ai

import (
	"sort"

	"token_system/internal/store"
)

type Hit struct {
	DocumentID int64   `json:"document_id"`
	ChunkID    int64   `json:"chunk_id"`
	ChunkIndex int     `json:"chunk_index"`
	Content    string  `json:"content"`
	Score      float32 `json:"score"`
}

type VectorStore interface {
	Search(collection string, query []float32, topK int) ([]Hit, error)
	ReplaceDocument(doc store.KBDocument, collection string, chunks []store.KBChunk) error
}

type SQLVectors struct {
	Store *store.Store
}

func (v SQLVectors) Search(collection string, query []float32, topK int) ([]Hit, error) {
	if topK <= 0 {
		topK = 4
	}
	rows, err := v.Store.ListChunksByCollection(collection)
	if err != nil {
		return nil, err
	}
	type scored struct {
		hit   Hit
		score float32
	}
	all := make([]scored, 0, len(rows))
	for _, row := range rows {
		vec := DecodeVector(row.Embedding)
		all = append(all, scored{
			hit: Hit{
				DocumentID: row.DocumentID,
				ChunkID:    row.ID,
				ChunkIndex: row.ChunkIndex,
				Content:    row.Content,
			},
			score: Cosine(query, vec),
		})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].score > all[j].score })
	if len(all) > topK {
		all = all[:topK]
	}
	out := make([]Hit, 0, len(all))
	for _, s := range all {
		if s.score <= 0 {
			continue
		}
		h := s.hit
		h.Score = s.score
		out = append(out, h)
	}
	return out, nil
}

func (v SQLVectors) ReplaceDocument(doc store.KBDocument, collection string, chunks []store.KBChunk) error {
	for i := range chunks {
		chunks[i].CollectionRef = collection
		chunks[i].TenantID = doc.TenantID
		chunks[i].KBID = doc.KBID
		chunks[i].DocumentID = doc.ID
	}
	return v.Store.ReplaceDocumentChunks(doc, chunks)
}
