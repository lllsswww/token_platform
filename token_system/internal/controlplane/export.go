package controlplane

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

const exportStaleAfter = 15 * time.Minute

var (
	errExportTooLarge     = errors.New("export too large")
	errExportShort        = errors.New("export short")
	errObjectStoreMissing = errors.New("object store missing")
	errCatalogMissing     = errors.New("catalog missing")
	errBillingMissing     = errors.New("billing missing")
)

func exportUserError(err error) (code, msg string) {
	switch {
	case errors.Is(err, errObjectStoreMissing):
		return "OBJECT_STORE_NOT_CONFIGURED", "对象存储未配置，无法保存导出文件"
	case errors.Is(err, errCatalogMissing):
		return "CATALOG_NOT_CONFIGURED", "商品目录未配置，无法导出"
	case errors.Is(err, errBillingMissing):
		return "BILLING_NOT_CONFIGURED", "对账服务未配置，无法导出工单"
	case errors.Is(err, errExportTooLarge):
		return "EXPORT_TOO_LARGE", fmt.Sprintf("符合条件的行数超过 %d，请缩小筛选范围后再导出", exportMaxRows)
	case errors.Is(err, errExportShort):
		return "EXPORT_FAILED", "导出没有读全，已中止，没有生成文件"
	default:
		return "EXPORT_FAILED", "导出失败，请稍后重试"
	}
}

func exportFailStatus(err error) int {
	switch {
	case errors.Is(err, errObjectStoreMissing), errors.Is(err, errCatalogMissing), errors.Is(err, errBillingMissing):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

// exportReady reports whether this process can write a file of kind.
// A missing dependency fails the task; it never writes a file into the repo.
func (s *Server) exportReady(kind string) error {
	if s == nil || s.Objects == nil {
		return errObjectStoreMissing
	}
	switch kind {
	case exportProvisioning, exportResource:
		if s.Catalog == nil || s.Catalog.Store == nil {
			return errCatalogMissing
		}
	case exportRecon:
		if s.Billing == nil {
			return errBillingMissing
		}
	}
	return nil
}

func (s *Server) createExport(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	var in struct {
		Kind    string         `json:"kind"`
		Filters map[string]any `json:"filters"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	kind := strings.TrimSpace(in.Kind)
	need, known := exportCapability[kind]
	if !known {
		failCode(c, http.StatusBadRequest, "不认识的导出类型", "EXPORT_KIND_UNKNOWN")
		return
	}
	if !ident.Has(need) {
		abortJSON(c, http.StatusForbidden, "missing capability "+need)
		return
	}
	scope := int64(0)
	if id, scoped := s.scopeTenantID(c); scoped {
		scope = id
	}
	if kind == exportRecon && scope > 0 {
		abortJSON(c, http.StatusForbidden, "platform session required")
		return
	}
	filters, err := normalizeExportFilters(kind, in.Filters, scope)
	if err != nil {
		failCode(c, http.StatusBadRequest, err.Error(), "INVALID_FILTER")
		return
	}
	filtersJSON := exportFiltersJSON(filters)
	if len(filtersJSON) > 8192 {
		failCode(c, http.StatusBadRequest, "筛选条件过长", "INVALID_FILTER")
		return
	}
	if s.Store == nil || s.Store.DB == nil {
		failCode(c, http.StatusServiceUnavailable, "导出服务暂时不可用", "SERVICE_UNAVAILABLE")
		return
	}
	task, created, err := s.Store.InsertExportTask(c.Request.Context(), store.ExportTask{
		ActorUserID:   ident.User.ID,
		ScopeTenantID: scope,
		Kind:          kind,
		Fingerprint:   exportFingerprint(ident.User.ID, scope, kind, filters),
		FiltersJSON:   filtersJSON,
	})
	if err != nil {
		log.Printf("export insert: %v", err)
		fail(c, http.StatusInternalServerError, "export insert failed")
		return
	}
	readyErr := s.exportReady(kind)
	if readyErr != nil && task.Status == "pending" {
		code, msg := exportUserError(readyErr)
		if failErr := s.Store.FailExportTask(c.Request.Context(), task.ID, code, msg); failErr != nil {
			log.Printf("export %d fail: %v", task.ID, failErr)
		}
		task.Status = "failed"
		task.ErrorCode = code
		task.ErrorMessage = msg
	}
	s.noteExportAudit(c, task)
	if readyErr != nil && task.Status == "failed" {
		code, msg := exportUserError(readyErr)
		failCode(c, exportFailStatus(readyErr), msg, code)
		return
	}
	if task.Status == "pending" {
		s.kickExport()
	}
	c.JSON(http.StatusOK, exportDTO(task, !created))
}

func (s *Server) getExport(c *gin.Context) {
	task, ok := s.exportForCaller(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, exportDTO(task, false))
}

func (s *Server) downloadExport(c *gin.Context) {
	task, ok := s.exportForCaller(c)
	if !ok {
		return
	}
	if task.Status != "succeeded" || task.ObjectKey == "" {
		msg := "导出文件还没有准备好"
		code := "EXPORT_NOT_READY"
		if task.Status == "failed" && task.ErrorMessage != "" {
			msg = task.ErrorMessage
		}
		if task.Status == "failed" && task.ErrorCode != "" {
			code = task.ErrorCode
		}
		failCode(c, http.StatusConflict, msg, code)
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "对象存储未配置，无法保存导出文件", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	body, obj, err := s.Objects.Get(c.Request.Context(), task.ObjectKey)
	if err != nil {
		log.Printf("export %d get: %v", task.ID, err)
		failCode(c, http.StatusNotFound, "导出文件不存在，请重新导出", "EXPORT_NOT_READY")
		return
	}
	defer body.Close()
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", exportContentDisposition(task.Kind, task.CreatedAt))
	c.Header("Cache-Control", "no-store")
	if obj.Size > 0 {
		c.Header("Content-Length", strconv.FormatInt(obj.Size, 10))
	}
	c.Status(http.StatusOK)
	if _, err := io.Copy(c.Writer, body); err != nil {
		log.Printf("export %d send: %v", task.ID, err)
	}
}

func (s *Server) exportForCaller(c *gin.Context) (store.ExportTask, bool) {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return store.ExportTask{}, false
	}
	id, ok := pathID(c)
	if !ok {
		return store.ExportTask{}, false
	}
	if s.Store == nil || s.Store.DB == nil {
		failCode(c, http.StatusServiceUnavailable, "导出服务暂时不可用", "SERVICE_UNAVAILABLE")
		return store.ExportTask{}, false
	}
	task, err := s.Store.GetExportTaskForActor(c.Request.Context(), id, ident.User.ID)
	if errors.Is(err, sql.ErrNoRows) {
		failCode(c, http.StatusNotFound, "导出任务不存在", "NOT_FOUND")
		return store.ExportTask{}, false
	}
	if err != nil {
		log.Printf("export get %d: %v", id, err)
		fail(c, http.StatusInternalServerError, "export get failed")
		return store.ExportTask{}, false
	}
	need := exportCapability[task.Kind]
	if need == "" || !ident.Has(need) {
		abortJSON(c, http.StatusForbidden, "missing capability "+need)
		return store.ExportTask{}, false
	}
	if task.Kind == exportRecon {
		if _, scoped := s.scopeTenantID(c); scoped {
			abortJSON(c, http.StatusForbidden, "platform session required")
			return store.ExportTask{}, false
		}
	}
	return task, true
}

func (s *Server) noteExportAudit(c *gin.Context, task store.ExportTask) {
	if task.ID <= 0 {
		return
	}
	c.Set(ctxAuditTargetID, strconv.FormatInt(task.ID, 10))
	created := ""
	if !task.CreatedAt.IsZero() {
		created = task.CreatedAt.Format(time.RFC3339Nano)
	}
	filters := json.RawMessage(task.FiltersJSON)
	if len(filters) == 0 || !json.Valid(filters) {
		filters = json.RawMessage("{}")
	}
	auditCapture(c, nil, gin.H{
		"kind":            task.Kind,
		"filters":         filters,
		"scope_tenant_id": task.ScopeTenantID,
		"created_at":      created,
	})
	if task.ScopeTenantID > 0 {
		auditTenant(c, task.ScopeTenantID)
	}
}

func exportDTO(task store.ExportTask, reused bool) gin.H {
	filters := json.RawMessage(task.FiltersJSON)
	if len(filters) == 0 || !json.Valid(filters) {
		filters = json.RawMessage("{}")
	}
	body := gin.H{
		"id":         task.ID,
		"kind":       task.Kind,
		"status":     task.Status,
		"filters":    filters,
		"row_count":  task.RowCount,
		"error":      task.ErrorMessage,
		"error_code": task.ErrorCode,
		"reused":     reused,
		"created_at": task.CreatedAt.Format(time.RFC3339Nano),
	}
	if task.FinishedAt.Valid {
		body["finished_at"] = task.FinishedAt.Time.Format(time.RFC3339Nano)
	}
	if task.Status == "succeeded" {
		body["download_path"] = fmt.Sprintf("/api/v1/exports/%d/file", task.ID)
	}
	return body
}

func exportContentDisposition(kind string, at time.Time) string {
	title := exportFileTitle[kind]
	if title == "" {
		title = "export"
	}
	if at.IsZero() {
		at = time.Now()
	}
	name := title + "-" + at.In(time.Local).Format("20060102-1504") + ".csv"
	escaped := strings.ReplaceAll(url.QueryEscape(name), "+", "%20")
	return `attachment; filename="export.csv"; filename*=UTF-8''` + escaped
}

func (s *Server) exportWake() chan struct{} {
	s.exportOnce.Do(func() {
		s.exportKick = make(chan struct{}, 1)
	})
	return s.exportKick
}

func (s *Server) kickExport() {
	ch := s.exportWake()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// RunExports builds pending CSV files until ctx is cancelled. One file is
// written to the object store; a second submit of the same export joins the
// task that is already pending instead of starting another.
func (s *Server) RunExports(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	ch := s.exportWake()
	s.drainExports(ctx)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-ch:
		}
		s.drainExports(ctx)
	}
}

func (s *Server) drainExports(ctx context.Context) {
	if s == nil || s.Store == nil || s.Store.DB == nil {
		return
	}
	if err := s.Store.ReclaimStaleExports(ctx, time.Now().Add(-exportStaleAfter)); err != nil {
		log.Printf("export reclaim: %v", err)
	}
	for {
		if ctx.Err() != nil {
			return
		}
		ids, err := s.Store.ListPendingExportIDs(ctx, 4)
		if err != nil {
			log.Printf("export pending: %v", err)
			return
		}
		if len(ids) == 0 {
			return
		}
		progressed := false
		for _, id := range ids {
			ok, err := s.Store.ClaimExportTask(ctx, id)
			if err != nil {
				log.Printf("export claim %d: %v", id, err)
				continue
			}
			if !ok {
				continue
			}
			progressed = true
			s.runExportTask(ctx, id)
		}
		if !progressed {
			return
		}
	}
}

func (s *Server) runExportTask(ctx context.Context, id int64) {
	task, err := s.Store.GetExportTask(ctx, id)
	if err != nil {
		log.Printf("export load %d: %v", id, err)
		return
	}
	if err := s.exportReady(task.Kind); err != nil {
		code, msg := exportUserError(err)
		_ = s.Store.FailExportTask(ctx, id, code, msg)
		return
	}
	body, n, err := s.renderExport(ctx, task)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		code, msg := exportUserError(err)
		log.Printf("export %d render: %v", id, err)
		_ = s.Store.FailExportTask(ctx, id, code, msg)
		return
	}
	key := fmt.Sprintf("exports/%d.csv", id)
	if err := s.Objects.Put(ctx, key, bytes.NewReader(body), int64(len(body)), "text/csv; charset=utf-8"); err != nil {
		if ctx.Err() != nil {
			return
		}
		log.Printf("export %d put: %v", id, err)
		_ = s.Store.FailExportTask(ctx, id, "EXPORT_FAILED", "导出文件没有写入对象存储")
		return
	}
	if err := s.Store.FinishExportTask(ctx, id, key, n); err != nil {
		log.Printf("export %d finish: %v", id, err)
	}
}
