package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"token_system/internal/objectstore"
	"token_system/internal/store"
)

const (
	maxReferenceImages = 10
	maxReferencePlusN  = 15
	maxReferenceOne    = 15 << 20
	maxReferenceBytes  = 30 << 20
	maxArchiveOne      = 30 << 20
	maxArchiveBytes    = 120 << 20
	archiveWorkers     = 4
)

var errNoTaskStore = errors.New("media task store unavailable")
var errImageTooLarge = errors.New("image too large")

func (h *Handler) loadReferences(ctx context.Context, tenantID int64, ids []string) ([]string, []string, error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	if h == nil || h.Objects == nil || h.Tasks == nil {
		return nil, nil, errText("参考图不存在或无权使用")
	}
	encoded := make([]string, 0, len(ids))
	keys := make([]string, 0, len(ids))
	var total int64
	for _, id := range ids {
		task, err := h.Tasks.GetMediaTask(id)
		if err != nil || task.TenantID != tenantID || task.Kind != "reference" || task.Status != "pending" {
			return nil, nil, errText("参考图不存在或无权使用")
		}
		var meta struct {
			Key string `json:"key"`
		}
		if json.Unmarshal([]byte(task.ResultJSON), &meta) != nil || strings.TrimSpace(meta.Key) == "" {
			return nil, nil, errText("参考图不存在或无权使用")
		}
		if err := objectstore.AssertTenantPrefix(meta.Key, tenantID); err != nil {
			return nil, nil, errText("参考图不存在或无权使用")
		}
		rc, _, err := h.Objects.Get(ctx, meta.Key)
		if err != nil {
			return nil, nil, errText("参考图不存在或无权使用")
		}
		raw, readErr := io.ReadAll(io.LimitReader(rc, maxReferenceOne+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, nil, errText("参考图不存在或无权使用")
		}
		if int64(len(raw)) > maxReferenceOne {
			return nil, nil, errText("单张参考图不能超过 15 MB")
		}
		ext, _, ok := objectstore.SniffImage(raw)
		if !ok || (ext != "jpg" && ext != "png") {
			return nil, nil, errText("参考图仅支持 JPEG、PNG")
		}
		total += int64(len(raw))
		if total > maxReferenceBytes {
			return nil, nil, errText("参考图合计不能超过 30 MB")
		}
		encoded = append(encoded, base64.StdEncoding.EncodeToString(raw))
		keys = append(keys, meta.Key)
	}
	return encoded, keys, nil
}

func (h *Handler) consumeReferences(tenantID int64, ids []string, keys []string) {
	if h == nil || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if h.Objects != nil {
		for _, key := range keys {
			_ = h.Objects.Delete(ctx, key)
		}
	}
	if h.Tasks == nil {
		return
	}
	now := time.Now()
	for _, id := range ids {
		task, err := h.Tasks.GetMediaTask(id)
		if err != nil || task.TenantID != tenantID || task.Kind != "reference" {
			continue
		}
		task.Status = "consumed"
		task.FinishedAt = &now
		_ = h.Tasks.UpdateMediaTask(task)
	}
}

func (h *Handler) archiveImages(tenantID int64, taskID string, sources []string) []store.ImageFile {
	if h == nil || h.Objects == nil || h.Tasks == nil || len(sources) == 0 {
		return nil
	}
	parent, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sem := make(chan struct{}, archiveWorkers)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var total int64
	saved := make([]store.ImageFile, 0, len(sources))
	for i, src := range sources {
		wg.Add(1)
		go func(index int, src string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-parent.Done():
				return
			}
			mu.Lock()
			full := total >= maxArchiveBytes
			mu.Unlock()
			if full {
				return
			}
			imgCtx, imgCancel := context.WithTimeout(parent, 10*time.Second)
			defer imgCancel()
			file, n, err := h.saveOne(imgCtx, tenantID, taskID, index, src)
			if err != nil || n <= 0 {
				return
			}
			mu.Lock()
			keep := total < maxArchiveBytes
			if keep {
				total += n
				saved = append(saved, file)
			}
			mu.Unlock()
			if !keep && h.Objects != nil {
				_ = h.Objects.Delete(context.Background(), file.Key)
			}
		}(i, src)
	}
	wg.Wait()
	sort.Slice(saved, func(i, j int) bool { return saved[i].Index < saved[j].Index })
	return saved
}

func (h *Handler) saveOne(ctx context.Context, tenantID int64, taskID string, index int, src string) (store.ImageFile, int64, error) {
	body, err := openImageBody(ctx, h.client(), src)
	if err != nil {
		return store.ImageFile{}, 0, err
	}
	defer body.Close()
	prefix, err := readUpTo(body, 32)
	if err != nil {
		return store.ImageFile{}, 0, err
	}
	ext, ct, ok := objectstore.SniffImage(prefix)
	if !ok {
		return store.ImageFile{}, 0, errors.New("unrecognized image")
	}
	key, err := objectstore.StudioImageObjectKey(tenantID, taskID, index, ext)
	if err != nil {
		return store.ImageFile{}, 0, err
	}
	if err := objectstore.AssertTenantPrefix(key, tenantID); err != nil {
		return store.ImageFile{}, 0, err
	}
	counted := &maxReader{r: io.MultiReader(bytes.NewReader(prefix), body), max: maxArchiveOne}
	if err := h.Objects.Put(ctx, key, counted, 0, ct); err != nil {
		_ = h.Objects.Delete(context.Background(), key)
		return store.ImageFile{}, 0, err
	}
	return store.ImageFile{Index: index, Key: key, ContentType: ct}, counted.n, nil
}

func (h *Handler) deleteObjects(files []store.ImageFile) {
	if h == nil || h.Objects == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, file := range files {
		_ = h.Objects.Delete(ctx, file.Key)
	}
}

func openImageBody(ctx context.Context, client *http.Client, src string) (io.ReadCloser, error) {
	if client == nil {
		client = http.DefaultClient
	}
	lower := strings.ToLower(src)
	if strings.HasPrefix(lower, "data:") {
		comma := strings.Index(src, ",")
		if comma < 0 {
			return nil, errors.New("bad data url")
		}
		payload := src[comma+1:]
		var r io.Reader = strings.NewReader(payload)
		if strings.Contains(strings.ToLower(src[:comma]), ";base64") {
			r = base64.NewDecoder(base64.StdEncoding, strings.NewReader(payload))
		}
		return io.NopCloser(r), nil
	}
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		return nil, errors.New("unsupported image url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, errors.New("image fetch failed")
	}
	return resp.Body, nil
}

func readUpTo(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, n)
	got, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return buf[:got], nil
	}
	if err != nil {
		return nil, err
	}
	return buf[:got], nil
}

type maxReader struct {
	r   io.Reader
	n   int64
	max int64
}

func (m *maxReader) Read(p []byte) (int, error) {
	if m.n > m.max {
		return 0, errImageTooLarge
	}
	if remain := m.max - m.n + 1; int64(len(p)) > remain {
		p = p[:remain]
	}
	n, err := m.r.Read(p)
	m.n += int64(n)
	if m.n > m.max {
		return n, errImageTooLarge
	}
	return n, err
}
