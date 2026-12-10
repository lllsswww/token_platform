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
	"token_system/internal/gateway/gwctx"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/media"
	"token_system/internal/gateway/middleware"
	"token_system/internal/gateway/respcache"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/safety"
	"token_system/internal/snapshot"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type Deps struct {
	Holder         *holder.Holder
	Picker         routepicker.Picker
	Forward        *forward.Forwarder
	Tokens         tokenstore.Store
	Touch          tokenstore.Toucher
	Stack          *admission.Stack
	Billing        billing.RPC
	Redis          *redis.Client
	HoldTTL        time.Duration
	Heartbeat      time.Duration
	InternalKey    string
	Parents        usage.ParentBook
	Metrics        *observe.Registry
	Tracer         *observe.Tracer
	Instance       string
	FailPolicy     string
	Safety         *safety.Guard
	Blacklist      tokenstore.BlacklistChecker
	IPBlacklist    auth.IPBlacklist
	ClientIPSource string
	DenyPending    bool
	Media          *media.Handler
	ResponseCache  *respcache.Cache
	// FailoverAttempts is 1, 2, or 3. Zero means 1, the single-attempt path.
	FailoverAttempts int
	FailoverBudget   time.Duration
	StickyRoute      string
	StickyTTL        time.Duration
	KeyRotation      bool
	RouteKV          routing.StringKV
}

func NewEngine(h *holder.Holder, picker routepicker.Picker, fwd *forward.Forwarder, tokens tokenstore.Store, touch tokenstore.Toucher, stack *admission.Stack) *gin.Engine {
	return New(Deps{Holder: h, Picker: picker, Forward: fwd, Tokens: tokens, Touch: touch, Stack: stack})
}

func New(d Deps) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(middleware.CORS())
	r.Use(middleware.Access(d.Metrics, d.Tracer, d.Instance))

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"ok":       true,
			"instance": d.Instance,
			"policy":   d.FailPolicy,
		})
	})
	r.GET("/readyz", func(c *gin.Context) {
		snap := d.Holder.Get()
		if snap == nil || snap.Version == "" || snap.Version == "0" && len(snap.Routes) == 0 {
			c.JSON(http.StatusServiceUnavailable, gin.H{"ok": false, "ready": false, "instance": d.Instance})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "ready": true, "instance": d.Instance, "snapshot": snap.Version})
	})
	r.GET("/metrics", func(c *gin.Context) {
		if d.Metrics == nil {
			c.String(http.StatusOK, "")
			return
		}
		c.Header("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		c.String(http.StatusOK, observe.PrometheusText(d.Metrics.Snapshot()))
	})

	guard := d.Safety
	if guard == nil {
		guard = safety.New(nil, nil)
	}
	authOpts := auth.Options{
		InternalKey:    d.InternalKey,
		Parents:        d.Parents,
		Blacklist:      d.Blacklist,
		IPBlacklist:    d.IPBlacklist,
		ClientIPSource: d.ClientIPSource,
		DenyPending:    d.DenyPending,
	}
	if authOpts.Blacklist == nil {
		if bl, ok := d.Tokens.(tokenstore.BlacklistChecker); ok {
			authOpts.Blacklist = bl
		}
	}
	if d.Media == nil {
		d.Media = &media.Handler{}
	}
	cacheMode := "off"
	if d.ResponseCache != nil && d.ResponseCache.Exact() {
		cacheMode = "exact"
	}
	attempts := d.FailoverAttempts
	if attempts < 1 {
		attempts = 1
	}
	if d.Forward != nil {
		d.Forward.Metrics = d.Metrics
		d.Forward.ResponseCache = d.ResponseCache
		picker := (*routing.Picker)(nil)
		if rp, ok := d.Picker.(*routing.Picker); ok {
			picker = rp
		}
		d.Forward.Loop = &forward.Loop{
			MaxAttempts:  attempts,
			Budget:       d.FailoverBudget,
			Sticky:       d.StickyRoute,
			StickyTTL:    d.StickyTTL,
			KeyRotation:  d.KeyRotation,
			KV:           d.RouteKV,
			Picker:       picker,
			Snap:         func() *snapshot.Snapshot { return d.Holder.Get() },
			ProcessCache: cacheMode,
		}
		d.Media.OnComplete = d.Forward.OnComplete
		if d.Media.HTTP == nil {
			d.Media.HTTP = d.Forward.Client
		}
		if d.Forward.ActivatePending == nil {
			if act, ok := d.Tokens.(tokenstore.Activator); ok {
				d.Forward.ActivatePending = act
			} else if act, ok := d.Touch.(tokenstore.Activator); ok {
				d.Forward.ActivatePending = act
			}
		}
	}
	routeOpt := middleware.RouteOptions{
		MaxAttempts: attempts,
		Budget:      d.FailoverBudget,
		Sticky:      d.StickyRoute,
		StickyTTL:   d.StickyTTL,
		KV:          d.RouteKV,
		Cache:       cacheMode,
	}
	v1 := r.Group("/v1")
	v1.Use(middleware.RequestID(), middleware.AuthOpts(d.Tokens, d.Touch, authOpts))
	{
		v1.GET("/models", listModels(d.Holder))
		chain := []gin.HandlerFunc{
			middleware.RateLimit(d.Holder, d.Stack),
			middleware.Quota(d.Holder, d.Stack),
			middleware.Validate(d.Holder),
			middleware.ContentInput(d.Holder, guard),
			middleware.ResponseCacheWith(d.Holder, d.ResponseCache, routing.ProcessPolicy{
				Attempts: attempts, Sticky: d.StickyRoute, Cache: cacheMode,
			}),
			middleware.RouteWith(d.Holder, d.Picker, routeOpt),
			middleware.Freeze(d.Billing, d.Redis, d.HoldTTL, d.Heartbeat),
			middleware.ContentOutput(d.Holder, guard),
			d.Forward.Handle,
		}
		v1.POST("/chat/completions", chain...)
		v1.POST("/completions", chain...)
		v1.POST("/embeddings", chain...)
		pre := []gin.HandlerFunc{
			middleware.RateLimit(d.Holder, d.Stack),
			middleware.Quota(d.Holder, d.Stack),
			middleware.Validate(d.Holder),
			middleware.ContentInput(d.Holder, guard),
			middleware.RouteWith(d.Holder, d.Picker, routeOpt),
		}
		v1.POST("/images/generations", append(append(pre,
			middleware.Freeze(d.Billing, d.Redis, d.HoldTTL, d.Heartbeat),
			middleware.ContentOutput(d.Holder, guard),
		), d.Media.Images)...)
		v1.POST("/videos", append(pre, d.Media.Videos)...)
		v1.POST("/audio/speech", append(pre, d.Media.Speech)...)
		v1.GET("/videos/:id", d.Media.GetVideo)
	}

	return r
}

func listModels(h *holder.Holder) gin.HandlerFunc {
	return func(c *gin.Context) {
		snap := h.Get()
		names := make([]string, 0)
		if snap != nil {
			for name, routes := range snap.Routes {
				if len(routes) == 0 || len(snap.Visible(name, gwctx.TenantID(c))) == 0 {
					continue
				}
				if !gwctx.InternalStep(c) && !snap.ModelAuthorized(gwctx.TenantID(c), gwctx.TokenID(c), name) {
					continue
				}
				names = append(names, name)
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
	WatchSnapshot(ctx, loader, h, observe.Bus{}, every)
}

func WatchSnapshot(ctx context.Context, loader configloader.Loader, h *holder.Holder, bus observe.Bus, every time.Duration) {
	if every <= 0 {
		every = 2 * time.Second
	}
	load := func() {
		if remote := bus.Current(ctx); remote != "" {
			prev := h.Get()
			if prev != nil && prev.Version == remote {
				return
			}
		}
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
		if snap.Version != "" {
			bus.Publish(ctx, snap.Version)
		}
	}
	load()
	notify := make(chan struct{}, 1)
	if bus.RDB != nil {
		go func() {
			sub := bus.RDB.Subscribe(ctx, observe.ChanSnapshot)
			defer sub.Close()
			ch := sub.Channel()
			for {
				select {
				case <-ctx.Done():
					return
				case _, ok := <-ch:
					if !ok {
						return
					}
					select {
					case notify <- struct{}{}:
					default:
					}
				}
			}
		}()
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			load()
		case <-notify:
			load()
		}
	}
}
