package middleware

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/httperr"
	"token_system/internal/safety"

	"github.com/gin-gonic/gin"
)

var errOutputBlocked = errors.New("output blocked")

func ContentInput(h *holder.Holder, guard *safety.Guard) gin.HandlerFunc {
	if guard == nil {
		guard = safety.Default()
	}
	return func(c *gin.Context) {
		gwctx.SetGate(c, "safety")
		rid := gwctx.RequestID(c)
		raw := peekBody(c)
		for _, model := range safetyModels(c) {
			res := guard.CheckInput(c.Request.Context(), h.Get(), safety.Input{
				RequestID: rid,
				TenantID:  gwctx.TenantID(c),
				Model:     model,
				Path:      c.Request.URL.Path,
				Body:      raw,
			})
			if !res.OK() {
				abortSafety(c, rid, res.Code, res.Msg)
				return
			}
			if len(res.Body) > 0 {
				raw = res.Body
				c.Set(gwctx.RawBodyKey, res.Body)
				c.Request.Body = io.NopCloser(bytes.NewReader(res.Body))
				c.Request.ContentLength = int64(len(res.Body))
			}
		}
		gwctx.Mark(c, "safety")
		c.Next()
	}
}

func ContentOutput(h *holder.Holder, guard *safety.Guard) gin.HandlerFunc {
	if guard == nil {
		guard = safety.Default()
	}
	return func(c *gin.Context) {
		snap := h.Get()
		need := false
		for _, model := range safetyModels(c) {
			if guard.NeedOutput(snap, gwctx.TenantID(c), model, c.Request.URL.Path) {
				need = true
				break
			}
		}
		if !need {
			c.Next()
			return
		}
		orig := c.Writer
		wrap := &safetyWriter{
			ResponseWriter: orig,
			guard:          guard,
			holder:         h,
			c:              c,
		}
		c.Writer = wrap
		c.Next()
		c.Writer = orig
		if wrap.stream {
			if wrap.blocked {
				discardCachedAfterBlock(c)
			}
			if wrap.blocked && !wrap.flushed {
				orig.Header().Del("Content-Length")
				httperr.OutputBlocked(c, gwctx.RequestID(c), "response blocked by content safety")
			}
			return
		}
		if wrap.status >= 400 && wrap.status != 0 {
			if wrap.status != 0 && !orig.Written() {
				orig.WriteHeader(wrap.status)
			}
			_, _ = orig.Write(wrap.buf.Bytes())
			return
		}
		body := wrap.buf.Bytes()
		rewritten := false
		for _, model := range safetyModels(c) {
			res := guard.CheckOutput(c.Request.Context(), h.Get(), safety.Output{
				RequestID:   gwctx.RequestID(c),
				TenantID:    gwctx.TenantID(c),
				Model:       model,
				Path:        c.Request.URL.Path,
				ContentType: wrap.Header().Get("Content-Type"),
				Body:        body,
				Flushed:     orig.Written(),
			})
			if !res.OK() {
				orig.Header().Del("Content-Length")
				discardCachedAfterBlock(c)
				httperr.OutputBlocked(c, gwctx.RequestID(c), res.Msg)
				return
			}
			if len(res.Body) > 0 {
				body = res.Body
				rewritten = true
			}
		}
		if rewritten {
			wrap.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		status := wrap.status
		if status == 0 {
			status = http.StatusOK
		}
		if !orig.Written() {
			orig.WriteHeader(status)
		}
		_, _ = orig.Write(body)
	}
}

func abortSafety(c *gin.Context, rid, code, msg string) {
	switch code {
	case httperr.CodeContentRisky:
		httperr.ContentRisky(c, rid, msg)
	case httperr.CodeOutputBlocked:
		httperr.OutputBlocked(c, rid, msg)
	default:
		httperr.ContentBlocked(c, rid, msg)
	}
}

type safetyWriter struct {
	gin.ResponseWriter
	guard   *safety.Guard
	holder  *holder.Holder
	c       *gin.Context
	buf     bytes.Buffer
	accum   []byte
	status  int
	stream  bool
	blocked bool
	flushed bool
	header  bool
}

func (w *safetyWriter) WriteHeader(code int) {
	w.status = code
	ct := strings.ToLower(w.Header().Get("Content-Type"))
	w.stream = strings.Contains(ct, "text/event-stream")
	if w.stream {
		return
	}
}

func (w *safetyWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.stream {
		return w.buf.Write(b)
	}
	w.accum = append(w.accum, b...)
	var rewriters []func(string) string
	for _, model := range safetyModels(w.c) {
		block, rewriter := w.guard.ScanOutputChunk(
			w.c.Request.Context(),
			w.holder.Get(),
			gwctx.TenantID(w.c),
			model,
			w.c.Request.URL.Path,
			gwctx.RequestID(w.c),
			w.accum,
		)
		if block {
			w.blocked = true
			if w.flushed {
				return 0, errOutputBlocked
			}
			return len(b), errOutputBlocked
		}
		if rewriter != nil {
			rewriters = append(rewriters, rewriter)
		}
	}
	out := b
	for _, rewriter := range rewriters {
		out = safety.RewriteSSEChunk(out, rewriter)
	}
	if !w.header {
		w.ResponseWriter.WriteHeader(w.status)
		w.header = true
	}
	n, err := w.ResponseWriter.Write(out)
	if n > 0 {
		w.flushed = true
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
	if err != nil {
		return n, err
	}
	return len(b), nil
}

func (w *safetyWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *safetyWriter) Status() int {
	if w.blocked && !w.flushed {
		return http.StatusForbidden
	}
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *safetyWriter) Written() bool {
	if w.stream {
		return w.flushed || w.ResponseWriter.Written()
	}
	return w.buf.Len() > 0 || w.status != 0
}

func (w *safetyWriter) Size() int {
	if w.stream {
		return w.ResponseWriter.Size()
	}
	return w.buf.Len()
}

func safetyModels(c *gin.Context) []string {
	model := strings.TrimSpace(gwctx.PublicModel(c))
	models := []string{model}
	if alt := strings.TrimSpace(gwctx.DegradedTo(c)); alt != "" && alt != model {
		models = append(models, alt)
	}
	return models
}

func (w *safetyWriter) Flush() {
	if w.stream && w.header {
		if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
			flusher.Flush()
		}
	}
}
