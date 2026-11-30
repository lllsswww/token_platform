package controlplane

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"token_system/internal/routing"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func (s *Server) channelHealth(ch store.Channel) routing.ChannelHealth {
	if s == nil || s.Routing == nil {
		return routing.Describe(routing.Probe{}, false, routing.BreakerState{}, ch.Status)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	p, ok := s.Routing.ProbeOf(ctx, ch.ID)
	br := s.Routing.BreakerOf(ctx, ch.ID)
	return routing.Describe(p, ok, br, ch.Status)
}

func (s *Server) observeRouting(c *gin.Context) {
	channels, err := s.Store.ListChannels()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	routes, err := s.Store.ListRoutes()
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	modelsByChannel := map[int64][]string{}
	for _, r := range routes {
		if r.Status != "enabled" {
			continue
		}
		modelsByChannel[r.ChannelID] = append(modelsByChannel[r.ChannelID], r.PublicModel)
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 800*time.Millisecond)
	defer cancel()
	hits := map[string]map[int64]int64{}
	if s.Routing != nil {
		hits = s.Routing.HitCounts(ctx)
	}
	items := make([]gin.H, 0, len(channels))
	open := 0
	unhealthy := 0
	for _, ch := range channels {
		h := s.channelHealth(ch)
		if h.Breaker == routing.BreakerOpen {
			open++
		}
		if h.Status == "unhealthy" {
			unhealthy++
		}
		inflight := int64(0)
		var ewma any
		if s.Routing != nil {
			inflight = s.Routing.Inflight(ctx, ch.ID)
			if ms, ok := s.Routing.LatencyMS(ctx, ch.ID); ok {
				ewma = ms
			}
		}
		items = append(items, gin.H{
			"channel_id":    ch.ID,
			"channel_name":  ch.Name,
			"adapter":       ch.Adapter,
			"base_url":      ch.BaseURL,
			"health_path":   ch.HealthPath,
			"status":        ch.Status,
			"health":        h,
			"models":        modelsByChannel[ch.ID],
			"inflight":      inflight,
			"ewma_ms":       ewma,
			"selector_hits": channelHits(hits, ch.ID),
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":          items,
		"redis":          s.Routing != nil,
		"route_selector": routing.NormalizeSelector(s.RouteSelector),
		"open_breakers":  open,
		"unhealthy":      unhealthy,
		"selector_hits":  selectorHitSummary(hits),
	})
}

func channelHits(hits map[string]map[int64]int64, channelID int64) gin.H {
	out := gin.H{}
	for _, name := range routing.SelectorNames() {
		out[name] = hits[name][channelID]
	}
	return out
}

func selectorHitSummary(hits map[string]map[int64]int64) gin.H {
	out := gin.H{}
	for _, name := range routing.SelectorNames() {
		var total int64
		channels := gin.H{}
		for id, n := range hits[name] {
			channels[strconv.FormatInt(id, 10)] = n
			total += n
		}
		out[name] = gin.H{"total": total, "channels": channels}
	}
	return out
}
