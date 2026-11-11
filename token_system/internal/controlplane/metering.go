package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"token_system/internal/metering"
	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

func (s *Server) getMeteringPipeline(c *gin.Context) {
	topic := s.KafkaTopic
	if topic == "" {
		topic = usage.TopicUsageEvent
	}
	group := s.KafkaGroup
	if group == "" {
		group = usage.GroupMetering
	}
	lag := usage.FetchGroupLag(c.Request.Context(), s.KafkaBrokers, topic, group)
	dltCount, err := s.Store.CountOpenDeadLetters()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"topic":           lag.Topic,
		"group":           lag.Group,
		"lag":             lag.Lag,
		"kafka_ok":        lag.Available,
		"kafka_error":     lag.Error,
		"last_consume_at": metering.LastConsumeAt(c.Request.Context(), s.Redis),
		"dead_letter":     dltCount,
		"recent":          metering.RecentFromRedis(c.Request.Context(), s.Redis),
	})
}

func (s *Server) listMeteringRecords(c *gin.Context) {
	q := store.UsageRecordQuery{
		Model:    strings.TrimSpace(c.Query("model")),
		Page:     intQuery(c, "page", 1),
		PageSize: intQuery(c, "page_size", 20),
	}
	var ok bool
	if q.TenantID, ok = optionalInt64Query(c, "tenant_id"); !ok {
		return
	}
	if q.ChannelID, ok = optionalInt64Query(c, "channel_id"); !ok {
		return
	}
	if q.From, ok = optionalTimeQuery(c, "from"); !ok {
		return
	}
	if q.To, ok = optionalTimeQuery(c, "to"); !ok {
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		if q.TenantID != 0 && q.TenantID != scopeID {
			fail(c, http.StatusForbidden, "outside data scope")
			return
		}
		q.TenantID = scopeID
	}
	items, total, err := s.Store.ListUsageRecords(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, row := range items {
		out = append(out, recordDTO(row))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     out,
		"total":     total,
		"page":      q.Page,
		"page_size": q.PageSize,
	})
}

func (s *Server) listMeteringRecordEvents(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	rec, err := s.Store.GetUsageRecord(id)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, rec.TenantID) {
		return
	}
	qPage := intQuery(c, "page", 1)
	qSize := intQuery(c, "page_size", 20)
	items, total, err := s.Store.ListUsageEventsForRecord(rec, qPage, qSize)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]usageDTO, 0, len(items))
	for _, row := range items {
		out = append(out, toUsageDTO(row))
	}
	c.JSON(http.StatusOK, gin.H{
		"record":    recordDTO(rec),
		"items":     out,
		"total":     total,
		"page":      qPage,
		"page_size": qSize,
	})
}

func (s *Server) listDeadLetters(c *gin.Context) {
	openOnly := c.Query("open") != "0"
	page := intQuery(c, "page", 1)
	size := intQuery(c, "page_size", 20)
	items, total, err := s.Store.ListDeadLetters(openOnly, page, size)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if scopeID, scoped := s.scopeTenantID(c); scoped {
		filtered := make([]store.DeadLetter, 0, len(items))
		for _, row := range items {
			if row.TenantID == scopeID {
				filtered = append(filtered, row)
			}
		}
		items = filtered
	}
	out := make([]gin.H, 0, len(items))
	for _, row := range items {
		out = append(out, dltDTO(row))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     out,
		"total":     total,
		"page":      page,
		"page_size": size,
	})
}

func (s *Server) replayDeadLetter(c *gin.Context) {
	var in struct {
		RequestID string `json:"request_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	rid := strings.TrimSpace(in.RequestID)
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	row, err := s.Store.LatestDeadLetter(rid)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if s.denyIfOutsideScope(c, row.TenantID) {
		return
	}
	if s.Producer == nil {
		failCode(c, http.StatusServiceUnavailable, "kafka producer unavailable", "KAFKA_UNAVAILABLE")
		return
	}
	ev, err := metering.DecodeEvent(row.Payload)
	if err != nil {
		fail(c, http.StatusBadRequest, "dead letter payload is not a usage event")
		return
	}
	if ev.RequestID == "" {
		ev.RequestID = rid
	}
	if err := s.Producer.Emit(context.Background(), ev); err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.Store.MarkDeadLetterReplayed(row.ID); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":         true,
		"request_id": ev.RequestID,
		"replayed":   true,
	})
}

func recordDTO(row store.UsageRecord) gin.H {
	return gin.H{
		"id":            row.ID,
		"tenant_id":     row.TenantID,
		"tenant_name":   row.TenantName,
		"model":         row.Model,
		"channel_id":    row.ChannelID,
		"channel_name":  row.ChannelName,
		"period_start":  row.PeriodStart.UTC().Format(time.RFC3339),
		"period_end":    row.PeriodEnd.UTC().Format(time.RFC3339),
		"request_count": row.RequestCount,
		"total_tokens":  row.TotalTokens,
		"updated_at":    row.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func dltDTO(row store.DeadLetter) gin.H {
	out := gin.H{
		"id":            row.ID,
		"request_id":    row.RequestID,
		"tenant_id":     row.TenantID,
		"error_message": row.ErrorMessage,
		"retry_count":   row.RetryCount,
		"created_at":    row.CreatedAt.UTC().Format(time.RFC3339Nano),
		"open":          row.ReplayedAt == nil,
	}
	if row.ReplayedAt != nil {
		out["replayed_at"] = row.ReplayedAt.UTC().Format(time.RFC3339Nano)
	}
	if len(row.Payload) > 0 && json.Valid(row.Payload) {
		out["payload"] = json.RawMessage(row.Payload)
	}
	return out
}
