package controlplane

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/objectstore"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func tinyStudioPNG() []byte {
	raw, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==")
	if err != nil {
		panic(err)
	}
	return raw
}

type memStudio struct {
	mu   sync.Mutex
	rows map[string]store.MediaTask
}

func (m *memStudio) InsertMediaTask(t store.MediaTask) error {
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

func (m *memStudio) GetMediaTask(id string) (store.MediaTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.rows[id]
	if !ok {
		return store.MediaTask{}, errors.New("not found")
	}
	return t, nil
}

func (m *memStudio) UpdateMediaTask(t store.MediaTask) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[t.ID]; !ok {
		return errors.New("not found")
	}
	m.rows[t.ID] = t
	return nil
}

func (m *memStudio) CountPendingReferences(tenantID int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, row := range m.rows {
		if row.TenantID == tenantID && row.Kind == "reference" && row.Status == "pending" {
			n++
		}
	}
	return n, nil
}

func (m *memStudio) ListImageTasks(tenantID int64, limit int, before time.Time, beforeID string) ([]store.MediaTask, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	rows := make([]store.MediaTask, 0)
	for _, row := range m.rows {
		if row.TenantID != tenantID || row.Kind != "image" || row.Status != "done" {
			continue
		}
		if !before.IsZero() && beforeID != "" {
			if !row.CreatedAt.Before(before) && !(row.CreatedAt.Equal(before) && row.ID < beforeID) {
				continue
			}
		}
		rows = append(rows, row)
	}
	for i := 1; i < len(rows); i++ {
		for j := i; j > 0; j-- {
			if studioNewer(rows[j-1], rows[j]) {
				break
			}
			rows[j-1], rows[j] = rows[j], rows[j-1]
		}
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return rows, nil
}

func studioNewer(a, b store.MediaTask) bool {
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.After(b.CreatedAt)
	}
	return a.ID > b.ID
}

func studioIdent(name string, tenantID int64) auth.Identity {
	id := tenantID
	return auth.Identity{
		User:         auth.UserInfo{ID: tenantID, Name: name},
		Capabilities: []string{"playground.execute"},
		DataScope:    auth.DataScope{Type: "tenant", TenantID: &id},
	}
}

func studioRouter(ident auth.Identity, objects objectstore.Store, db studioStore) *gin.Engine {
	s := &Server{
		Auth:     &stubAuth{name: ident.User.Name, password: "secret1", ident: ident},
		Sessions: auth.NewMemoryStore(time.Hour),
		Objects:  objects,
		studioDB: db,
	}
	return s.Engine()
}

func doMultipart(r *gin.Engine, path, filename string, body []byte, cookies []*http.Cookie) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		panic(err)
	}
	_, _ = part.Write(body)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestStudioReferenceUploadAndLimit(t *testing.T) {
	fs := objectstore.NewFS(t.TempDir())
	db := &memStudio{}
	r := studioRouter(studioIdent("tenant-a", 12), fs, db)
	cks := loginEntry(t, r, "tenant-a", "secret1", "portal")
	png := tinyStudioPNG()

	up := doMultipart(r, "/api/v1/studio/references", "a.png", png, cks)
	if up.Code != http.StatusCreated {
		t.Fatalf("upload %d %s", up.Code, up.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(up.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatal(up.Body.String())
	}
	got := doJSON(r, http.MethodGet, "/api/v1/studio/references/"+created.ID, "", cks)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != "image/png" || !bytes.Equal(got.Body.Bytes(), png) {
		t.Fatalf("preview %d %s %d", got.Code, got.Header().Get("Content-Type"), got.Body.Len())
	}
	other := studioRouter(studioIdent("tenant-b", 13), fs, db)
	otherCks := loginEntry(t, other, "tenant-b", "secret1", "portal")
	denied := doJSON(other, http.MethodGet, "/api/v1/studio/references/"+created.ID, "", otherCks)
	if denied.Code != http.StatusNotFound {
		t.Fatalf("cross tenant preview %d %s", denied.Code, denied.Body.String())
	}
	del := doJSON(r, http.MethodDelete, "/api/v1/studio/references/"+created.ID, "", cks)
	if del.Code != http.StatusOK {
		t.Fatalf("delete %d %s", del.Code, del.Body.String())
	}
	missing := doJSON(r, http.MethodGet, "/api/v1/studio/references/"+created.ID, "", cks)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("after delete %d", missing.Code)
	}

	db.mu.Lock()
	for i := 0; i < maxPendingStudioReferences; i++ {
		id := "pend-" + itoa(i)
		db.rows[id] = store.MediaTask{ID: id, TenantID: 12, Kind: "reference", Status: "pending", BillQuantity: "0"}
	}
	db.mu.Unlock()
	blocked := doMultipart(r, "/api/v1/studio/references", "b.png", png, cks)
	if blocked.Code != http.StatusBadRequest || !strings.Contains(blocked.Body.String(), "未使用的参考图过多，请先移除一些或先生成") {
		t.Fatalf("limit %d %s", blocked.Code, blocked.Body.String())
	}
	n, err := db.CountPendingReferences(12)
	if err != nil || n != maxPendingStudioReferences {
		t.Fatalf("pending %d %v", n, err)
	}
}

func TestStudioImageListAndDownload(t *testing.T) {
	fs := objectstore.NewFS(t.TempDir())
	db := &memStudio{}
	png := tinyStudioPNG()
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	stamp := time.Date(2026, 3, 1, 2, 3, 4, int(5*time.Millisecond), time.UTC)
	pngKey := "12/studio/image/img-b/0.png"
	jpegKey := "12/studio/image/img-a/1.jpg"
	if err := fs.Put(context.Background(), pngKey, bytes.NewReader(png), int64(len(png)), "application/octet-stream"); err != nil {
		t.Fatal(err)
	}
	if err := fs.Put(context.Background(), jpegKey, bytes.NewReader(jpeg), int64(len(jpeg)), "image/png"); err != nil {
		t.Fatal(err)
	}
	_ = db.InsertMediaTask(store.MediaTask{
		ID: "img-b", TenantID: 12, Kind: "image", Status: "done", Prompt: "雨后",
		ResultJSON:   `{"size":"3:2","n":2,"reference_count":1,"files":[{"index":0,"key":"12/studio/image/img-b/0.png","content_type":"image/png"}]}`,
		BillQuantity: "2", BillUnit: "image", CreatedAt: stamp,
	})
	_ = db.InsertMediaTask(store.MediaTask{
		ID: "img-a", TenantID: 12, Kind: "image", Status: "done", Prompt: "窗边",
		ResultJSON:   `{"size":"1:1","n":2,"reference_count":0,"files":[{"index":1,"key":"12/studio/image/img-a/1.jpg","content_type":"image/png"}]}`,
		BillQuantity: "2", BillUnit: "image", CreatedAt: stamp,
	})
	_ = db.InsertMediaTask(store.MediaTask{
		ID: "img-other", TenantID: 13, Kind: "image", Status: "done", Prompt: "别人的",
		ResultJSON:   `{"size":"1:1","n":1,"reference_count":0,"files":[{"index":0,"key":"13/studio/image/img-other/0.png","content_type":"image/png"}]}`,
		BillQuantity: "1", BillUnit: "image", CreatedAt: stamp.Add(time.Minute),
	})

	r := studioRouter(studioIdent("tenant-a", 12), fs, db)
	cks := loginEntry(t, r, "tenant-a", "secret1", "portal")
	list := doJSON(r, http.MethodGet, "/api/v1/studio/images", "", cks)
	if list.Code != http.StatusOK {
		t.Fatalf("list %d %s", list.Code, list.Body.String())
	}
	var page struct {
		Data []struct {
			ID    string `json:"id"`
			Cover string `json:"cover"`
		} `json:"data"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Data) != 2 || page.Data[0].ID != "img-b" || page.Data[1].ID != "img-a" {
		t.Fatalf("%s", list.Body.String())
	}
	if page.Data[0].Cover != "/api/v1/studio/images/img-b/files/0" {
		t.Fatalf("cover %s", page.Data[0].Cover)
	}
	cursor := doJSON(r, http.MethodGet, "/api/v1/studio/images?before_created_at="+stamp.Format(time.RFC3339Nano)+"&before_id=img-b", "", cks)
	var next struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(cursor.Body.Bytes(), &next); err != nil || len(next.Data) != 1 || next.Data[0].ID != "img-a" {
		t.Fatalf("cursor %d %s", cursor.Code, cursor.Body.String())
	}

	file := doJSON(r, http.MethodGet, "/api/v1/studio/images/img-b/files/0?download=1", "", cks)
	if file.Code != http.StatusOK || !bytes.Equal(file.Body.Bytes(), png) {
		t.Fatalf("png download %d %d", file.Code, file.Body.Len())
	}
	disp := file.Header().Get("Content-Disposition")
	if !strings.Contains(disp, "attachment") || !strings.Contains(disp, ".png") {
		t.Fatalf("disposition %s", disp)
	}
	jpg := doJSON(r, http.MethodGet, "/api/v1/studio/images/img-a/files/1?download=1", "", cks)
	jpgDisp := jpg.Header().Get("Content-Disposition")
	if jpg.Code != http.StatusOK || !strings.Contains(jpgDisp, ".jpg") || strings.Contains(jpgDisp, ".png") {
		t.Fatalf("jpeg disposition %d %s", jpg.Code, jpgDisp)
	}
	missing := doJSON(r, http.MethodGet, "/api/v1/studio/images/img-b/files/1", "", cks)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing index %d", missing.Code)
	}

	other := studioRouter(studioIdent("tenant-b", 13), fs, db)
	otherCks := loginEntry(t, other, "tenant-b", "secret1", "portal")
	hidden := doJSON(other, http.MethodGet, "/api/v1/studio/images", "", otherCks)
	if hidden.Code != http.StatusOK || strings.Contains(hidden.Body.String(), "img-b") || strings.Contains(hidden.Body.String(), "雨后") {
		t.Fatalf("other list %s", hidden.Body.String())
	}
	blocked := doJSON(other, http.MethodGet, "/api/v1/studio/images/img-b/files/0", "", otherCks)
	if blocked.Code != http.StatusNotFound {
		t.Fatalf("other download %d %s", blocked.Code, blocked.Body.String())
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
