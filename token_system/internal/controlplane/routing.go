package controlplane

import (
	"context"
	"net/http"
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
		items = append(items, gin.H{
			"channel_id":   ch.ID,
			"channel_name": ch.Name,
			"base_url":     ch.BaseURL,
			"health_path":  ch.HealthPath,
			"status":       ch.Status,
			"health":       h,
			"models":       modelsByChannel[ch.ID],
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"items":          items,
		"redis":          s.Routing != nil,
		"route_selector": routing.NormalizeSelector(s.RouteSelector),
		"open_breakers":  open,
		"unhealthy":      unhealthy,
	})
}
