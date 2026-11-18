package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

// DefaultProvisionSSEInterval is how often an open console stream checks the
// job table when PROVISION_SSE_INTERVAL is unset.
const DefaultProvisionSSEInterval = time.Second

// provisionSSEBatch is the most job changes one tick will write. A full batch
// is drained before the handler waits again.
const provisionSSEBatch = 50

// ParseProvisionSSEInterval reads PROVISION_SSE_INTERVAL.
// Empty, or a value that does not parse, means the default (the Server field
// stays 0 and the handler uses DefaultProvisionSSEInterval). "0" and "off"
// disable the stream.
func ParseProvisionSSEInterval(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if raw == "0" || strings.EqualFold(raw, "off") {
		return -1
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

func (s *Server) provisionSSEInterval() time.Duration {
	if s == nil || s.ProvisionSSEInterval == 0 {
		return DefaultProvisionSSEInterval
	}
	return s.ProvisionSSEInterval
}

// provisioningEvents streams job status changes to an open console page.
// Billing runs in another process, so this does not listen for an in-memory
// signal: it tails provisioning_job.updated_at. The page refetches the row.
func (s *Server) provisioningEvents(c *gin.Context) {
	interval := s.provisionSSEInterval()
	if interval < 0 {
		failCode(c, http.StatusNotFound, "开通状态推送已关闭", "SSE_DISABLED")
		return
	}
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	if cat.Store == nil || cat.Store.DB == nil {
		failCode(c, http.StatusServiceUnavailable, "catalog is not configured", "CATALOG_NOT_CONFIGURED")
		return
	}
	var tenantID int64
	if id, scoped := s.scopeTenantID(c); scoped {
		if id <= 0 {
			abortJSON(c, http.StatusForbidden, "outside data scope")
			return
		}
		tenantID = id
	}

	cursorAt, cursorID, ok := s.eventCursor(c, cat.Store, tenantID)
	if !ok {
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.WriteHeader(http.StatusOK)
	if err := writeSSE(c.Writer, "ready", "{}"); err != nil {
		return
	}
	c.Writer.Flush()

	ctx := c.Request.Context()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.pushJobChanges(ctx, c, cat.Store, tenantID, &cursorAt, &cursorID) {
				c.Writer.Flush()
				return
			}
			c.Writer.Flush()
		}
	}
}

// eventCursor is where this stream starts. since, when present, is the newest
// updated_at the page already shows, so a change that landed between the list
// request and this connection is still delivered. A bad since is a 400 and ok
// is false (the response has been written).
func (s *Server) eventCursor(c *gin.Context, store *catalog.Store, tenantID int64) (time.Time, string, bool) {
	raw := strings.TrimSpace(c.Query("since"))
	if raw == "" {
		at, id, err := store.LatestJobCursor(c.Request.Context(), tenantID)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return time.Time{}, "", false
		}
		return at, id, true
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		at, err = time.Parse(time.RFC3339, raw)
	}
	if err != nil {
		failCode(c, http.StatusBadRequest, "时间格式不正确：since", "INVALID_FILTER")
		return time.Time{}, "", false
	}
	return at, "", true
}

// pushJobChanges writes every job that moved past the cursor. It returns false
// when the stream should end (client gone, session gone, or the query failed).
func (s *Server) pushJobChanges(ctx context.Context, c *gin.Context, store *catalog.Store, tenantID int64, cursorAt *time.Time, cursorID *string) bool {
	if ctx.Err() != nil {
		return false
	}
	if !s.sessionStillThere(ctx, c) {
		_ = writeSSE(c.Writer, "bye", `{"reason":"session"}`)
		return false
	}
	for {
		changes, err := store.JobsChangedSince(ctx, *cursorAt, *cursorID, tenantID, provisionSSEBatch)
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			_ = writeSSE(c.Writer, "bye", `{"reason":"error"}`)
			return false
		}
		if len(changes) == 0 {
			return writeSSEComment(c.Writer, "ping") == nil
		}
		for _, ch := range changes {
			*cursorAt = ch.UpdatedAt
			*cursorID = ch.ProvisioningID
			if tenantID > 0 && ch.TenantID != tenantID {
				continue
			}
			raw, err := json.Marshal(ch)
			if err != nil {
				continue
			}
			if err := writeSSE(c.Writer, "job", string(raw)); err != nil {
				return false
			}
		}
		if len(changes) < provisionSSEBatch {
			return true
		}
	}
}

func (s *Server) sessionStillThere(ctx context.Context, c *gin.Context) bool {
	if s == nil || s.Sessions == nil || ctx.Err() != nil {
		return false
	}
	sid, err := c.Cookie(sessionCookie)
	if err != nil || strings.TrimSpace(sid) == "" {
		return false
	}
	_, err = s.Sessions.Get(ctx, sid)
	return err == nil
}

func writeSSE(w io.Writer, event, data string) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	return nil
}

func writeSSEComment(w io.Writer, text string) error {
	_, err := fmt.Fprintf(w, ": %s\n\n", text)
	return err
}
