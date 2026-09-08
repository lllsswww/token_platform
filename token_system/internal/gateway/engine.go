package gateway

import (
	"context"
	"log"
	"net/http"
	"time"

	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/middleware"
	"token_system/internal/gateway/routepicker"

	"github.com/gin-gonic/gin"
)

func NewEngine(h *holder.Holder, picker routepicker.Picker, fwd *forward.Forwarder) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.CORS())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	r.POST("/v1/chat/completions",
		middleware.RequestID(),
		middleware.Auth(),
		middleware.RateLimit(),
		middleware.Quota(),
		middleware.Validate(h),
		middleware.Route(h, picker),
		middleware.Freeze(),
		fwd.Handle,
	)

	return r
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
