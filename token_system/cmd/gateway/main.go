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
	"token_system/internal/billing"
	"token_system/internal/gateway"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/routing"
	"token_system/internal/secret"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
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
	var rdb *redis.Client
	if client, err := tokenstore.TryRedis(cfg.RedisAddr); err != nil {
		log.Printf("token cache: redis unavailable (%v); lookups go to control plane", err)
	} else {
		rdb = client
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		defer rdb.Close()
	}
	tokens := tokenstore.NewCached(src, cache, src)

	h := holder.New()
	loader := configloader.NewHTTP(cfg.SnapshotURL, resolver)
	fwd := forward.New(cfg.UpstreamTimeout)
	var stack *admission.Stack
	if rdb != nil {
		stack = admission.NewStack(admission.NewRedisCounter(rdb), cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
		log.Printf("admission: redis counters fail_policy=%s combine=%s", cfg.RedisFailPolicy, cfg.LimitCombine)
	}
	if stack == nil {
		stack = admission.NewStack(nil, cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
		log.Printf("admission: redis unavailable, fail_policy=%s", cfg.RedisFailPolicy)
	}

	emitter, stopUsage := buildUsageEmitter(cfg)
	defer stopUsage()
	col := usage.NewCollector(emitter)
	col.Stack = stack
	col.Snapshot = h.Get
	var parents usage.ParentBook
	var steps usage.StepSink
	if rdb != nil {
		parents = &usage.RedisParents{RDB: rdb}
		steps = &usage.RedisSteps{RDB: rdb}
	} else {
		parents = usage.NewMemoryParents()
		steps = usage.NewMemorySteps()
	}
	col.Steps = steps
	fwd.OnComplete = col.OnComplete

	var book routing.Book
	if rdb != nil {
		book = routing.NewRedisBook(rdb)
		log.Printf("routing health: redis %s", cfg.RedisAddr)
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
	var bill billing.RPC
	if cfg.BillingRPCURL != "" && cfg.BillingRPCURL != "off" {
		bill = billing.NewClient(cfg.BillingRPCURL)
		log.Printf("billing rpc: %s", cfg.BillingRPCURL)
	} else {
		log.Printf("billing rpc: off (Freeze is no-op)")
	}
	engine := gateway.New(gateway.Deps{
		Holder:      h,
		Picker:      picker,
		Forward:     fwd,
		Tokens:      tokens,
		Touch:       tokens,
		Stack:       stack,
		Billing:     bill,
		Redis:       rdb,
		HoldTTL:     cfg.HoldTTL,
		Heartbeat:   cfg.HoldHeartbeat,
		InternalKey: cfg.AIInternalKey,
		Parents:     parents,
	})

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

func buildUsageEmitter(cfg appconf.Conf) (usage.Emitter, func()) {
	noop := func() {}
	brokers := usage.ParseBrokers(cfg.KafkaBrokers)
	if len(brokers) == 0 {
		log.Printf("usage emitter: disabled (KAFKA_BROKERS empty/off); forwarding still works")
		return usage.DropEmitter{}, noop
	}
	if err := usage.EnsureTopics(context.Background(), brokers, cfg.KafkaTopic); err != nil {
		log.Printf("usage kafka topics: %v (writer will retry)", err)
	}
	ke, err := usage.NewKafkaEmitter(brokers, cfg.KafkaTopic)
	if err != nil {
		log.Printf("usage kafka: %v; events dropped", err)
		return usage.DropEmitter{}, noop
	}
	async := usage.NewAsync(ke, 4096, 2, 3)
	log.Printf("usage emitter: kafka %v topic=%s (mysql emitter off)", brokers, cfg.KafkaTopic)
	return async, func() {
		async.Close(2 * time.Second)
		_ = ke.Close()
	}
}
