package gateway

import (
	"context"
	"log"
	"net/http"
	"sort"
	"time"

	"token_system/internal/admission"
	"token_system/internal/billing"
	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/middleware"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type Deps struct {
	Holder      *holder.Holder
	Picker      routepicker.Picker
	Forward     *forward.Forwarder
	Tokens      tokenstore.Store
	Touch       tokenstore.Toucher
	Stack       *admission.Stack
	Billing     billing.RPC
	Redis       *redis.Client
	HoldTTL     time.Duration
	Heartbeat   time.Duration
	InternalKey string
	Parents     usage.ParentBook
}

func NewEngine(h *holder.Holder, picker routepicker.Picker, fwd *forward.Forwarder, tokens tokenstore.Store, touch tokenstore.Toucher, stack *admission.Stack) *gin.Engine {
	return New(Deps{Holder: h, Picker: picker, Forward: fwd, Tokens: tokens, Touch: touch, Stack: stack})
}

func New(d Deps) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.CORS())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	v1 := r.Group("/v1")
	v1.Use(middleware.RequestID(), middleware.AuthOpts(d.Tokens, d.Touch, auth.Options{
		InternalKey: d.InternalKey,
		Parents:     d.Parents,
	}))
	{
		v1.GET("/models", listModels(d.Holder))
		v1.POST("/chat/completions",
			middleware.RateLimit(d.Holder, d.Stack),
			middleware.Quota(d.Holder, d.Stack),
			middleware.Validate(d.Holder),
			middleware.Route(d.Holder, d.Picker),
			middleware.Freeze(d.Billing, d.Redis, d.HoldTTL, d.Heartbeat),
			d.Forward.Handle,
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
