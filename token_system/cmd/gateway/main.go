package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"token_system/internal/admission"
	"token_system/internal/appconf"
	"token_system/internal/gateway"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/routing"
	"token_system/internal/secret"
	"token_system/internal/tokenstore"

	"github.com/gin-gonic/gin"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	cfg := appconf.Load()
	resolver, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	src := tokenstore.NewHTTP(cfg.CPInternalURL)
	var cache tokenstore.Cache
	if rdb, err := tokenstore.TryRedis(cfg.RedisAddr); err != nil {
		log.Printf("token cache: redis unavailable (%v); lookups go to control plane", err)
	} else {
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		defer rdb.Close()
	}
	tokens := tokenstore.NewCached(src, cache, src)

	h := holder.New()
	loader := configloader.NewHTTP(cfg.SnapshotURL, resolver)
	fwd := forward.New(cfg.UpstreamTimeout)
	var stack *admission.Stack
	if cache != nil {
		if rc, ok := cache.(*tokenstore.RedisCache); ok && rc.RDB != nil {
			stack = admission.NewStack(admission.NewRedisCounter(rc.RDB), cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
			log.Printf("admission: redis counters fail_policy=%s combine=%s", cfg.RedisFailPolicy, cfg.LimitCombine)
		}
	}
	if stack == nil {
		stack = admission.NewStack(nil, cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
		log.Printf("admission: redis unavailable, fail_policy=%s", cfg.RedisFailPolicy)
	}
	var book routing.Book
	if cache != nil {
		if rc, ok := cache.(*tokenstore.RedisCache); ok && rc.RDB != nil {
			book = routing.NewRedisBook(rc.RDB)
			log.Printf("routing health: redis %s", cfg.RedisAddr)
		}
	}
	if book == nil {
		book = routing.NewMemoryBook()
		log.Printf("routing health: in-memory (instances will not share probe/breaker state)")
	}
	picker := routing.NewPicker(book, cfg.RouteSelector, cfg.HealthFailThreshold, routing.BreakerPolicy{
		FailRate:      cfg.BreakerFailRate,
		MinRequests:   cfg.BreakerMinRequests,
		OpenSeconds:   int(cfg.BreakerOpen / time.Second),
		HalfOpenMax:   cfg.BreakerHalfOpenMax,
		WindowSeconds: int(cfg.BreakerWindow / time.Second),
	})
	engine := gateway.NewEngine(h, picker, fwd, tokens, tokens, stack)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go gateway.PollSnapshot(ctx, loader, h, cfg.SnapshotPoll)
	go routing.RunProber(ctx, h, book, routing.ProbeConfig{
		Interval:      cfg.HealthProbeInterval,
		Timeout:       cfg.HealthProbeTimeout,
		FailThreshold: cfg.HealthFailThreshold,
		HealthyTTL:    cfg.HealthTTL,
	})

	srv := &http.Server{
		Addr:              cfg.GatewayAddr,
		Handler:           engine,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	log.Printf("gateway listening on %s snapshot=%s tokens=%s selector=%s", cfg.GatewayAddr, cfg.SnapshotURL, cfg.CPInternalURL, cfg.RouteSelector)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
