package controlplane

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"token_system/internal/objectstore"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const maxPendingStudioReferences = 30

// studioStore is the media_task access used by the studio image pages.
type studioStore interface {
	InsertMediaTask(store.MediaTask) error
	GetMediaTask(id string) (store.MediaTask, error)
	UpdateMediaTask(store.MediaTask) error
	ListImageTasks(tenantID int64, limit int, before time.Time, beforeID string) ([]store.MediaTask, error)
	CountPendingReferences(tenantID int64) (int, error)
}

func (s *Server) studioTasks() studioStore {
	if s == nil {
		return nil
	}
	if s.studioDB != nil {
		return s.studioDB
	}
	if s.Store == nil {
		return nil
	}
	return s.Store
}

func (s *Server) uploadStudioReference(c *gin.Context) {
	tenantID, ok := s.studioTenant(c)
	if !ok {
		return
	}
	tasks := s.studioTasks()
	if tasks == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	pending, err := tasks.CountPendingReferences(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if pending >= maxPendingStudioReferences {
		fail(c, http.StatusBadRequest, "未使用的参考图过多，请先移除一些或先生成")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		fail(c, http.StatusBadRequest, "file is required")
		return
	}
	if fh.Size > maxStudioReferenceBytes {
		fail(c, http.StatusBadRequest, "单张参考图不能超过 15 MB")
		return
	}
	src, err := fh.Open()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	defer src.Close()
	raw, err := io.ReadAll(io.LimitReader(src, maxStudioReferenceBytes+1))
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if int64(len(raw)) > maxStudioReferenceBytes {
		fail(c, http.StatusBadRequest, "单张参考图不能超过 15 MB")
		return
	}
	ext, contentType, okImg := objectstore.SniffImage(raw)
	if !okImg || (ext != "jpg" && ext != "png") {
		fail(c, http.StatusBadRequest, "参考图仅支持 JPEG、PNG")
		return
	}
	id := uuid.NewString()
	key, err := objectstore.StudioRefObjectKey(tenantID, id)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Objects.Put(c.Request.Context(), key, bytes.NewReader(raw), int64(len(raw)), contentType); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	meta, _ := json.Marshal(map[string]string{"key": key})
	if err := tasks.InsertMediaTask(store.MediaTask{
		ID:           id,
		RequestID:    id,
		TenantID:     tenantID,
		Kind:         "reference",
		Status:       "pending",
		ResultJSON:   string(meta),
		BillQuantity: "0",
	}); err != nil {
		_ = s.Objects.Delete(c.Request.Context(), key)
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id})
}

func (s *Server) getStudioReference(c *gin.Context) {
	tenantID, ok := s.studioTenant(c)
	if !ok {
		return
	}
	task, key, ok := s.ownReference(c, tenantID, c.Param("id"))
	if !ok {
		return
	}
	if task.Status != "pending" || key == "" {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	s.writeStudioObject(c, key, "", 0, false)
}

func (s *Server) deleteStudioReference(c *gin.Context) {
	tenantID, ok := s.studioTenant(c)
	if !ok {
		return
	}
	tasks := s.studioTasks()
	task, key, ok := s.ownReference(c, tenantID, c.Param("id"))
	if !ok {
		return
	}
	if task.Status != "pending" {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	if s.Objects != nil && key != "" {
		_ = s.Objects.Delete(c.Request.Context(), key)
	}
	now := time.Now()
	task.Status = "deleted"
	task.FinishedAt = &now
	if err := tasks.UpdateMediaTask(task); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (s *Server) listStudioImages(c *gin.Context) {
	tenantID, ok := s.studioTenant(c)
	if !ok {
		return
	}
	tasks := s.studioTasks()
	if tasks == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	before, beforeID, err := studioCursor(c)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	rows, err := tasks.ListImageTasks(tenantID, limit, before, beforeID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]gin.H, 0, len(rows))
	for _, row := range rows {
		items = append(items, studioImageItem(row))
	}
	c.JSON(http.StatusOK, gin.H{"data": items})
}

func (s *Server) getStudioImageFile(c *gin.Context) {
	tenantID, ok := s.studioTenant(c)
	if !ok {
		return
	}
	id := strings.TrimSpace(c.Param("id"))
	index, err := strconv.Atoi(c.Param("index"))
	if err != nil || index < 0 || !objectstore.ValidStudioID(id) {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	tasks := s.studioTasks()
	if tasks == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return
	}
	task, err := tasks.GetMediaTask(id)
	if err != nil || task.TenantID != tenantID || task.Kind != "image" || task.Status != "done" {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	parsed := parseImageResult(task.ResultJSON)
	var key string
	for _, file := range parsed.Files {
		if file.Index == index {
			key = file.Key
			break
		}
	}
	if key == "" {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	if err := objectstore.AssertTenantPrefix(key, tenantID); err != nil {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	s.writeStudioObject(c, key, id, index, c.Query("download") == "1")
}

func (s *Server) ownReference(c *gin.Context, tenantID int64, id string) (store.MediaTask, string, bool) {
	id = strings.TrimSpace(id)
	if !objectstore.ValidStudioID(id) {
		fail(c, http.StatusNotFound, "not found")
		return store.MediaTask{}, "", false
	}
	tasks := s.studioTasks()
	if tasks == nil {
		failCode(c, http.StatusServiceUnavailable, "studio unavailable", "STUDIO_UNAVAILABLE")
		return store.MediaTask{}, "", false
	}
	task, err := tasks.GetMediaTask(id)
	if err != nil || task.TenantID != tenantID || task.Kind != "reference" {
		fail(c, http.StatusNotFound, "not found")
		return store.MediaTask{}, "", false
	}
	var meta struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal([]byte(task.ResultJSON), &meta)
	if meta.Key != "" {
		if err := objectstore.AssertTenantPrefix(meta.Key, tenantID); err != nil {
			fail(c, http.StatusNotFound, "not found")
			return store.MediaTask{}, "", false
		}
	}
	return task, meta.Key, true
}

func (s *Server) writeStudioObject(c *gin.Context, key, id string, index int, attachment bool) {
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	rc, _, err := s.Objects.Get(c.Request.Context(), key)
	if err != nil {
		if errors.Is(err, objectstore.ErrNotFound) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rc.Close()
	prefix, err := readStudioPrefix(rc, 32)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	ext, contentType, ok := objectstore.SniffImage(prefix)
	if !ok {
		ext = "bin"
		contentType = "application/octet-stream"
	}
	if attachment && id != "" {
		filename := fmt.Sprintf("image-%s-%d.%s", id, index, ext)
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	}
	c.Header("Content-Type", contentType)
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(prefix)
	_, _ = io.Copy(c.Writer, rc)
}

func (s *Server) studioTenant(c *gin.Context) (int64, bool) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return 0, false
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return 0, false
	}
	return tenantID, true
}

func studioImageItem(row store.MediaTask) gin.H {
	parsed := parseImageResult(row.ResultJSON)
	sort.Slice(parsed.Files, func(i, j int) bool { return parsed.Files[i].Index < parsed.Files[j].Index })
	files := make([]gin.H, 0, len(parsed.Files))
	cover := ""
	for _, file := range parsed.Files {
		files = append(files, gin.H{"index": file.Index, "content_type": file.ContentType})
		if cover == "" {
			cover = fmt.Sprintf("/api/v1/studio/images/%s/files/%d", row.ID, file.Index)
		}
	}
	return gin.H{
		"id":              row.ID,
		"prompt":          row.Prompt,
		"size":            parsed.Size,
		"n":               parsed.N,
		"reference_count": parsed.ReferenceCount,
		"created_at":      row.CreatedAt.Format(time.RFC3339Nano),
		"cover":           cover,
		"files":           files,
	}
}

func parseImageResult(raw string) store.ImageResult {
	var parsed store.ImageResult
	if strings.TrimSpace(raw) != "" {
		_ = json.Unmarshal([]byte(raw), &parsed)
	}
	return parsed
}

func studioCursor(c *gin.Context) (time.Time, string, error) {
	rawTime := strings.TrimSpace(c.Query("before_created_at"))
	rawID := strings.TrimSpace(c.Query("before_id"))
	if rawTime == "" && rawID == "" {
		return time.Time{}, "", nil
	}
	if rawTime == "" || rawID == "" {
		return time.Time{}, "", errors.New("cursor requires before_created_at and before_id")
	}
	t, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil {
		t, err = time.Parse(time.RFC3339, rawTime)
	}
	if err != nil {
		return time.Time{}, "", errors.New("invalid before_created_at")
	}
	return t, rawID, nil
}

func readStudioPrefix(r io.Reader, n int) ([]byte, error) {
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

const maxStudioReferenceBytes = 15 << 20
