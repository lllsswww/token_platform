package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/objectstore"
	"token_system/internal/snapshot"
	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func tinyPNG() []byte {
	raw, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		panic(err)
	}
	return raw
}

type memTasks struct {
	mu   sync.Mutex
	rows map[string]store.MediaTask
}

func (m *memTasks) InsertMediaTask(t store.MediaTask) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.rows == nil {
		m.rows = map[string]store.MediaTask{}
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	m.rows[t.ID] = t
	return nil
}

func (m *memTasks) GetMediaTask(id string) (store.MediaTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.rows[id]
	if !ok {
		return store.MediaTask{}, errors.New("not found")
	}
	return t, nil
}

func (m *memTasks) UpdateMediaTask(t store.MediaTask) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[t.ID]; !ok {
		return errors.New("not found")
	}
	m.rows[t.ID] = t
	return nil
}

type failObjects struct{}

func (failObjects) Put(context.Context, string, io.Reader, int64, string) error {
	return errors.New("disk full")
}
func (failObjects) Get(context.Context, string) (io.ReadCloser, objectstore.Object, error) {
	return nil, objectstore.Object{}, objectstore.ErrNotFound
}
func (failObjects) Delete(context.Context, string) error { return nil }

func imageTarget(base string) snapshot.RouteTarget {
	return snapshot.RouteTarget{
		Adapter:       "volc_visual",
		BaseURL:       base,
		Credential:    "AKLTtest\nsecret",
		UpstreamModel: "jimeng_t2i_v40",
		ChannelID:     3,
		TimeoutMs:     20000,
	}
}

func runImages(h *Handler, tenant int64, body string, target snapshot.RouteTarget) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body))
	c.Set(gwctx.RawBodyKey, []byte(body))
	c.Set(gwctx.TenantIDKey, tenant)
	c.Set(gwctx.TokenIDKey, int64(7))
	c.Set(gwctx.RequestIDKey, "req-1")
	c.Set(gwctx.PublicModelKey, "jimeng")
	c.Set(gwctx.TargetKey, target)
	h.Images(c)
	return w
}

func rejectServer(t *testing.T) (*httptest.Server, *atomic.Bool) {
	t.Helper()
	called := &atomic.Bool{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Store(true)
		http.Error(w, "upstream", http.StatusInternalServerError)
	}))
	return srv, called
}

func TestImagesRejectsBadReferences(t *testing.T) {
	srv, called := rejectServer(t)
	defer srv.Close()
	h := &Handler{HTTP: srv.Client(), Tasks: &memTasks{}, Objects: objectstore.NewFS(t.TempDir())}
	target := imageTarget(srv.URL)

	t.Run("more than 10", func(t *testing.T) {
		called.Store(false)
		urls := make([]string, 11)
		for i := range urls {
			urls[i] = "https://cdn.example/a.jpg"
		}
		raw, _ := json.Marshal(map[string]any{"prompt": "雨后", "n": 1, "size": "1:1", "image_urls": urls})
		w := runImages(h, 12, string(raw), target)
		if w.Code != http.StatusBadRequest || called.Load() || !strings.Contains(w.Body.String(), "参考图最多 10 张") {
			t.Fatalf("status=%d called=%v body=%s", w.Code, called.Load(), w.Body.String())
		}
	})

	t.Run("n plus references", func(t *testing.T) {
		called.Store(false)
		urls := make([]string, 6)
		for i := range urls {
			urls[i] = "https://cdn.example/a.jpg"
		}
		raw, _ := json.Marshal(map[string]any{"prompt": "雨后", "n": 10, "size": "1:1", "image_urls": urls})
		w := runImages(h, 12, string(raw), target)
		if w.Code != http.StatusBadRequest || called.Load() || !strings.Contains(w.Body.String(), "参考图与生成张数合计不能超过 15 张") {
			t.Fatalf("status=%d called=%v body=%s", w.Code, called.Load(), w.Body.String())
		}
	})

	t.Run("not an image", func(t *testing.T) {
		called.Store(false)
		fs := h.Objects.(*objectstore.FS)
		key, err := objectstore.StudioRefObjectKey(12, "ref-text")
		if err != nil {
			t.Fatal(err)
		}
		if err := fs.Put(context.Background(), key, strings.NewReader("hello"), 5, "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := h.Tasks.InsertMediaTask(store.MediaTask{
			ID: "ref-text", TenantID: 12, Kind: "reference", Status: "pending",
			ResultJSON: `{"key":"` + key + `"}`, BillQuantity: "0",
		}); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"prompt": "雨后", "n": 1, "size": "1:1", "reference_ids": []string{"ref-text"}})
		w := runImages(h, 12, string(raw), target)
		if w.Code != http.StatusBadRequest || called.Load() || !strings.Contains(w.Body.String(), "参考图仅支持 JPEG、PNG") {
			t.Fatalf("status=%d called=%v body=%s", w.Code, called.Load(), w.Body.String())
		}
	})

	t.Run("over 30MB", func(t *testing.T) {
		called.Store(false)
		fs := objectstore.NewFS(t.TempDir())
		tasks := &memTasks{}
		h2 := &Handler{HTTP: srv.Client(), Tasks: tasks, Objects: fs}
		for i, n := range []int64{10 << 20, 10 << 20, (10 << 20) + 1} {
			id := "ref-big-" + string(rune('a'+i))
			key, err := objectstore.StudioRefObjectKey(12, id)
			if err != nil {
				t.Fatal(err)
			}
			header := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
			r := io.MultiReader(bytes.NewReader(header), io.LimitReader(zeroReader{}, n-int64(len(header))))
			if err := fs.Put(context.Background(), key, r, n, "image/png"); err != nil {
				t.Fatal(err)
			}
			if err := tasks.InsertMediaTask(store.MediaTask{
				ID: id, TenantID: 12, Kind: "reference", Status: "pending",
				ResultJSON: `{"key":"` + key + `"}`, BillQuantity: "0",
			}); err != nil {
				t.Fatal(err)
			}
		}
		raw, _ := json.Marshal(map[string]any{
			"prompt": "雨后", "n": 1, "size": "1:1",
			"reference_ids": []string{"ref-big-a", "ref-big-b", "ref-big-c"},
		})
		w := runImages(h2, 12, string(raw), target)
		if w.Code != http.StatusBadRequest || called.Load() || !strings.Contains(w.Body.String(), "参考图合计不能超过 30 MB") {
			t.Fatalf("status=%d called=%v body=%s", w.Code, called.Load(), w.Body.String())
		}
	})
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func TestImagesArchivesUpstreamURL(t *testing.T) {
	png := tinyPNG()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pic.png" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write(png)
			return
		}
		if r.URL.Query().Get("Action") == volcSubmit {
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"up-1"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["` + srv.URL + `/pic.png"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()

	fs := objectstore.NewFS(t.TempDir())
	tasks := &memTasks{}
	var done []usage.CompleteInfo
	h := &Handler{
		HTTP: srv.Client(), Tasks: tasks, Objects: fs,
		OnComplete: func(info usage.CompleteInfo) { done = append(done, info) },
	}
	w := runImages(h, 12, `{"prompt":"雨后","n":1,"size":"3:2"}`, imageTarget(srv.URL))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		TaskID       string `json:"task_id"`
		HistorySaved bool   `json:"history_saved"`
		Data         []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.TaskID == "" || !resp.HistorySaved || len(resp.Data) != 1 || resp.Data[0].URL != srv.URL+"/pic.png" {
		t.Fatalf("%s", w.Body.String())
	}
	task, err := tasks.GetMediaTask(resp.TaskID)
	if err != nil || task.Kind != "image" || task.Status != "done" || task.BillUnit != "image" {
		t.Fatalf("%+v %v", task, err)
	}
	if strings.Contains(task.ResultJSON, "http") || strings.Contains(task.ResultJSON, "base64") {
		t.Fatalf("result leaked %s", task.ResultJSON)
	}
	var parsed store.ImageResult
	if err := json.Unmarshal([]byte(task.ResultJSON), &parsed); err != nil || len(parsed.Files) != 1 || parsed.Size != "3:2" {
		t.Fatalf("%s %v", task.ResultJSON, err)
	}
	rc, _, err := fs.Get(context.Background(), parsed.Files[0].Key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, png) {
		t.Fatalf("stored %d bytes", len(got))
	}
	if len(done) != 1 || done[0].StatusCode != http.StatusOK || done[0].Media == nil || done[0].Media.Quantity != 1 || done[0].Media.Unit != "image" {
		t.Fatalf("%+v", done)
	}
}

func TestImagesHistorySurvivesStoreFailure(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pic.png" {
			_, _ = w.Write(tinyPNG())
			return
		}
		if r.URL.Query().Get("Action") == volcSubmit {
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"up-2"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["` + srv.URL + `/pic.png"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()

	assertKept := func(t *testing.T, h *Handler) {
		t.Helper()
		var done []usage.CompleteInfo
		h.OnComplete = func(info usage.CompleteInfo) { done = append(done, info) }
		h.HTTP = srv.Client()
		w := runImages(h, 12, `{"prompt":"雨后","n":1,"size":"1:1"}`, imageTarget(srv.URL))
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"task_id"`) {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
		var resp struct {
			HistorySaved bool `json:"history_saved"`
			Data         []struct {
				URL string `json:"url"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.HistorySaved || len(resp.Data) != 1 || resp.Data[0].URL != srv.URL+"/pic.png" {
			t.Fatalf("%s", w.Body.String())
		}
		if len(done) != 1 || done[0].StatusCode != http.StatusOK || done[0].Media == nil || done[0].Media.Quantity != 1 {
			t.Fatalf("%+v", done)
		}
	}

	t.Run("no object store", func(t *testing.T) {
		assertKept(t, &Handler{Tasks: &memTasks{}})
	})
	t.Run("put fails", func(t *testing.T) {
		assertKept(t, &Handler{Tasks: &memTasks{}, Objects: failObjects{}})
	})
}

func TestImagesPartialArchive(t *testing.T) {
	png := tinyPNG()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			_, _ = w.Write(png)
			return
		case "/bad.png":
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		if r.URL.Query().Get("Action") == volcSubmit {
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"up-3"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["` + srv.URL + `/ok.png","` + srv.URL + `/bad.png"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()

	fs := objectstore.NewFS(t.TempDir())
	tasks := &memTasks{}
	var qty float64
	h := &Handler{
		HTTP: srv.Client(), Tasks: tasks, Objects: fs,
		OnComplete: func(info usage.CompleteInfo) {
			if info.Media != nil {
				qty = info.Media.Quantity
			}
		},
	}
	w := runImages(h, 12, `{"prompt":"雨后","n":2,"size":"1:1"}`, imageTarget(srv.URL))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		TaskID       string `json:"task_id"`
		HistorySaved bool   `json:"history_saved"`
		Data         []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.TaskID == "" || resp.HistorySaved || len(resp.Data) != 2 || qty != 2 {
		t.Fatalf("qty=%v body=%s", qty, w.Body.String())
	}
	if resp.Data[0].URL != srv.URL+"/ok.png" || resp.Data[1].URL != srv.URL+"/bad.png" {
		t.Fatalf("%s", w.Body.String())
	}
	task, err := tasks.GetMediaTask(resp.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var parsed store.ImageResult
	if err := json.Unmarshal([]byte(task.ResultJSON), &parsed); err != nil || len(parsed.Files) != 1 || parsed.Files[0].Index != 0 {
		t.Fatalf("%s", task.ResultJSON)
	}
	rc, _, err := fs.Get(context.Background(), parsed.Files[0].Key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(got, png) {
		t.Fatal("saved bytes mismatch")
	}
}

func TestImagesConsumesLocalReference(t *testing.T) {
	png := tinyPNG()
	var sawBinary, sawURLs bool
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pic.png" {
			_, _ = w.Write(png)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if r.URL.Query().Get("Action") == volcSubmit {
			var obj map[string]json.RawMessage
			_ = json.Unmarshal(body, &obj)
			_, sawBinary = obj["binary_data_base64"]
			_, sawURLs = obj["image_urls"]
			_, _ = w.Write([]byte(`{"code":10000,"data":{"task_id":"up-4"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10000,"data":{"status":"done","image_urls":["` + srv.URL + `/pic.png"]}}`))
	}))
	defer srv.Close()
	old := PollEvery
	PollEvery = time.Millisecond
	defer func() { PollEvery = old }()

	fs := objectstore.NewFS(t.TempDir())
	tasks := &memTasks{}
	key, err := objectstore.StudioRefObjectKey(12, "ref-ok")
	if err != nil {
		t.Fatal(err)
	}
	if err := fs.Put(context.Background(), key, bytes.NewReader(png), int64(len(png)), "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := tasks.InsertMediaTask(store.MediaTask{
		ID: "ref-ok", TenantID: 12, Kind: "reference", Status: "pending",
		ResultJSON: `{"key":"` + key + `"}`, BillQuantity: "0",
	}); err != nil {
		t.Fatal(err)
	}
	h := &Handler{HTTP: srv.Client(), Tasks: tasks, Objects: fs}
	raw, _ := json.Marshal(map[string]any{"prompt": "雨后", "n": 1, "size": "1:1", "reference_ids": []string{"ref-ok"}})
	w := runImages(h, 12, string(raw), imageTarget(srv.URL))
	if w.Code != http.StatusOK || !sawBinary || sawURLs {
		t.Fatalf("status=%d binary=%v urls=%v body=%s", w.Code, sawBinary, sawURLs, w.Body.String())
	}
	if _, _, err := fs.Get(context.Background(), key); !errors.Is(err, objectstore.ErrNotFound) {
		t.Fatalf("reference object err=%v", err)
	}
	task, err := tasks.GetMediaTask("ref-ok")
	if err != nil || task.Status != "consumed" {
		t.Fatalf("%+v %v", task, err)
	}
}
