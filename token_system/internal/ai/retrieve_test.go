package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"token_system/internal/store"
)

type scriptVectors struct {
	hits []Hit
	err  error
}

func (s scriptVectors) Search(string, []float32, int) ([]Hit, error) { return s.hits, s.err }
func (s scriptVectors) ReplaceDocument(store.KBDocument, string, []store.KBChunk) error {
	return nil
}

func TestChineseOverlapBeatsUnrelated(t *testing.T) {
	vec := HashEmbedder{}.Embed([]string{
		"退款需要三个工作日，请准备订单号。",
		"请问退款多久",
		"机房温度告警阈值",
	})
	related := Cosine(vec[0], vec[1])
	unrelated := Cosine(vec[0], vec[2])
	if related <= unrelated {
		t.Fatalf("related %f should beat unrelated %f", related, unrelated)
	}
	if related <= 0 {
		t.Fatalf("shared characters scored %f", related)
	}
}

func TestKBSearchable(t *testing.T) {
	ready := store.KnowledgeBase{ID: 4, Status: store.KBActive, IndexStatus: store.IndexReady}
	if !kbSearchable(ready, 0) || !kbSearchable(ready, 4) {
		t.Fatal("ready active base should be searchable")
	}
	if kbSearchable(ready, 9) {
		t.Fatal("other knowledge base id")
	}
	if kbSearchable(store.KnowledgeBase{ID: 4, Status: "disabled", IndexStatus: store.IndexReady}, 0) {
		t.Fatal("disabled base")
	}
	if kbSearchable(store.KnowledgeBase{ID: 4, Status: store.KBActive, IndexStatus: store.IndexBuilding}, 0) {
		t.Fatal("building base")
	}
}

func TestSearchTenantRequiresTenant(t *testing.T) {
	svc := &Service{Store: &store.Store{}}
	if _, err := svc.searchTenant(context.Background(), 0, "退款", 0); err == nil {
		t.Fatal("missing tenant must not list every knowledge base")
	}
}

func TestAnswerRAGNoHitSkipsModel(t *testing.T) {
	svc := &Service{Store: &store.Store{}, Vectors: scriptVectors{}}
	kb := store.KnowledgeBase{IndexStatus: store.IndexReady, ChunkCount: 3, Status: store.KBActive}
	out, err := svc.AnswerRAG(context.Background(), "req-1", 7, kb, "退款多久", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if out.Content != noHitAnswer || len(out.Citations) != 0 || out.Steps != 1 {
		t.Fatalf("%+v", out)
	}
}

func TestAnswerRAGNotReadyStaysUnavailable(t *testing.T) {
	svc := &Service{Store: &store.Store{}, Vectors: scriptVectors{hits: []Hit{{Content: "x", Score: 1}}}}
	kb := store.KnowledgeBase{IndexStatus: store.IndexBuilding, ChunkCount: 3}
	_, err := svc.AnswerRAG(context.Background(), "req-1", 7, kb, "退款", "", "")
	pe, ok := asPlatform(err)
	if !ok || pe.status != http.StatusServiceUnavailable {
		t.Fatalf("%v", err)
	}
}

func TestAnswerRAGHitStillCallsGateway(t *testing.T) {
	svc := &Service{
		Store:   &store.Store{},
		Vectors: scriptVectors{hits: []Hit{{Content: "退款需要三个工作日", Score: 0.8, ChunkID: 1}}},
	}
	kb := store.KnowledgeBase{IndexStatus: store.IndexReady, ChunkCount: 1, Status: store.KBActive}
	_, err := svc.AnswerRAG(context.Background(), "req-1", 7, kb, "退款多久", "", "")
	if err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("hit must still call the model, got %v", err)
	}
}

func TestChatRejectsMissingTenant(t *testing.T) {
	api := &HTTPAPI{Svc: &Service{Store: &store.Store{}}}
	body := `{"model":"kb","messages":[{"role":"user","content":"退款"}]}`
	for _, hdr := range []string{"", "0", "nope"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
		if hdr != "" {
			req.Header.Set("X-Tenant-Id", hdr)
		}
		rr := httptest.NewRecorder()
		api.chat(rr, req)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "X-Tenant-Id") {
			t.Fatalf("header %q: %d %s", hdr, rr.Code, rr.Body.String())
		}
	}
}
