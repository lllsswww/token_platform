package gateway

import (
	"context"
	"log"
	"net/http"
	"sort"
	"time"

	"token_system/internal/admission"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/middleware"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/tokenstore"

	"github.com/gin-gonic/gin"
)

func NewEngine(h *holder.Holder, picker routepicker.Picker, fwd *forward.Forwarder, tokens tokenstore.Store, touch tokenstore.Toucher, stack *admission.Stack) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.CORS())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	v1 := r.Group("/v1")
	v1.Use(middleware.RequestID(), middleware.Auth(tokens, touch))
	{
		v1.GET("/models", listModels(h))
		v1.POST("/chat/completions",
			middleware.RateLimit(h, stack),
			middleware.Quota(h, stack),
			middleware.Validate(h),
			middleware.Route(h, picker),
			middleware.Freeze(),
			fwd.Handle,
		)
	}

	return r
}

func listModels(h *holder.Holder) gin.HandlerFunc {
	return func(c *gin.Context) {
		snap := h.Get()
		names := make([]string, 0)
		if snap != nil {
			for name, routes := range snap.Routes {
				if len(routes) > 0 {
					names = append(names, name)
				}
			}
		}
		sort.Strings(names)
		data := make([]gin.H, 0, len(names))
		for _, name := range names {
			data = append(data, gin.H{
				"id":       name,
				"object":   "model",
				"owned_by": "system",
			})
		}
		c.JSON(http.StatusOK, gin.H{"object": "list", "data": data})
	}
}

func PollSnapshot(ctx context.Context, loader configloader.Loader, h *holder.Holder, every time.Duration) {
	if every <= 0 {
		every = 2 * time.Second
	}
	load := func() {
		snap, err := loader.LoadSnapshot()
		if err != nil {
			log.Printf("snapshot load: %v", err)
			return
		}
		prev := h.Get()
		if prev != nil && prev.Version == snap.Version {
			return
		}
		h.Swap(snap)
		log.Printf("snapshot loaded version=%s routes=%d", snap.Version, len(snap.Routes))
	}
	load()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			load()
		}
	}
}
