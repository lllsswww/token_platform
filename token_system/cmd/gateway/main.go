package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"token_system/internal/admission"
	"token_system/internal/appconf"
	"token_system/internal/billing"
	"token_system/internal/gateway"
	"token_system/internal/gateway/auth"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/media"
	"token_system/internal/gateway/respcache"
	"token_system/internal/ha"
	"token_system/internal/objectstore"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/safety"
	"token_system/internal/secret"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	cfg := appconf.Load()
	if cfg.ResponseCacheErr != nil {
		log.Fatalf("response cache: %v", cfg.ResponseCacheErr)
	}
	if cfg.GatewayRouteErr != nil {
		log.Fatalf("gateway route: %v", cfg.GatewayRouteErr)
	}
	if strings.TrimSpace(cfg.AIInternalKey) == appconf.DefaultAIInternalKey {
		log.Printf("WARNING: AI_INTERNAL_KEY is the built-in development value. Set a random one before exposing /v1 beyond this host.")
	}
	resolver, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	src := tokenstore.NewHTTP(cfg.CPInternalURL)
	var cache tokenstore.Cache
	var rdb *redis.Client
	if client, err := tokenstore.TryRedisAuth(cfg.RedisAddr, cfg.RedisPassword); err != nil {
		log.Printf("token cache: redis unavailable (%v); lookups go to control plane", err)
	} else {
		rdb = client
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		defer rdb.Close()
	}
	tokens := tokenstore.NewCached(src, cache, src)

	instance := cfg.InstanceID
	if instance == "" {
		instance = ha.InstanceID("INSTANCE_ID")
	}
	metrics := observe.NewRegistry(instance)
	bus := observe.Bus{}
	var tracer *observe.Tracer
	alerts := &observe.Alerts{}

	h := holder.New()
	loader := configloader.NewHTTP(cfg.SnapshotURL, resolver)
	fwd := forward.New(cfg.UpstreamTimeout)
	var stack *admission.Stack
	if rdb != nil {
		bus.RDB = rdb
		alerts.RDB = rdb
		tracer = &observe.Tracer{RDB: rdb, TTL: observe.TraceTTL}
		stack = admission.NewStack(admission.NewRedisCounter(rdb), cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
		log.Printf("admission: redis counters fail_policy=%s combine=%s", cfg.RedisFailPolicy, cfg.LimitCombine)
	}
	if stack == nil {
		stack = admission.NewStack(nil, cfg.RedisFailPolicy, cfg.LimitCombine, cfg.TPMFallback)
		log.Printf("admission: redis unavailable, fail_policy=%s", cfg.RedisFailPolicy)
	}
	stack.OnRedisFail = func(err error) {
		metrics.RedisFail()
		alerts.Put(context.Background(), observe.Alert{
			ID:       "redis:fail",
			Severity: "yellow",
			Title:    "Redis 计数失败",
			Detail:   "限流/配额走 fail_policy=" + cfg.RedisFailPolicy,
			Source:   "gateway",
		})
	}
	warns := make(chan admission.QuotaWarn, 256)
	stack.OnQuotaWarn = func(w admission.QuotaWarn) {
		admission.TrySendQuota(warns, w)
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

	hits := safety.NewRedisHits(rdb)
	guard := safety.New(hits, safety.NewHTTPReviewer())

	var book routing.Book
	if rdb != nil {
		book = routing.NewRedisBook(rdb)
		log.Printf("routing health: redis %s", cfg.RedisAddr)
	}
	if book == nil {
		book = routing.NewMemoryBook()
		log.Printf("routing health: in-memory (instances will not share probe/breaker state)")
	}
	fwd.Stats = book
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
	var tasks *store.Store
	if db, err := store.Open(cfg.MySQLDSN); err != nil {
		log.Printf("media tasks: mysql unavailable (%v); video status stays unavailable", err)
	} else if err := db.Migrate(); err != nil {
		log.Printf("media tasks: migrate: %v", err)
		_ = db.Close()
	} else {
		tasks = db
		defer db.Close()
		log.Printf("media tasks: mysql ready")
	}
	var cacheKV respcache.KV
	if rdb != nil {
		cacheKV = respcache.RedisKV{RDB: rdb}
	} else {
		cacheKV = respcache.UnavailableKV{}
	}
	respCache := respcache.New(cacheKV, cfg.ResponseCacheMode, cfg.ResponseCacheTTL, cfg.ResponseCacheEpoch, metrics)
	log.Printf("response cache: mode=%s ttl=%s epoch=%d", respCache.Mode, respCache.TTL, respCache.Epoch)
	var routeKV routing.StringKV
	if rdb != nil {
		routeKV = routing.RedisKV{RDB: rdb}
	}
	budget := time.Duration(0)
	if cfg.FailoverBudgetSet {
		budget = cfg.FailoverTotalBudget
	}

	mediaHandler := &media.Handler{HTTP: fwd.Client, Objects: openGatewayObjects(cfg)}
	if tasks != nil {
		mediaHandler.Tasks = tasks
	}
	engine := gateway.New(gateway.Deps{
		Holder:           h,
		Media:            mediaHandler,
		Picker:           picker,
		Forward:          fwd,
		Tokens:           tokens,
		Touch:            tokens,
		Stack:            stack,
		Billing:          bill,
		Redis:            rdb,
		HoldTTL:          cfg.HoldTTL,
		Heartbeat:        cfg.HoldHeartbeat,
		InternalKey:      cfg.AIInternalKey,
		Parents:          parents,
		Metrics:          metrics,
		Tracer:           tracer,
		Instance:         instance,
		FailPolicy:       cfg.RedisFailPolicy,
		Safety:           guard,
		Blacklist:        tokens,
		IPBlacklist:      auth.NewHTTPIPBlacklist(cfg.CPInternalURL),
		ClientIPSource:   cfg.TokenClientIPSource,
		DenyPending:      !cfg.TokenPendingAllowed,
		ResponseCache:    respCache,
		FailoverAttempts: cfg.FailoverMaxAttempts,
		FailoverBudget:   budget,
		StickyRoute:      cfg.StickyRoute,
		StickyTTL:        cfg.StickyRouteTTL,
		KeyRotation:      cfg.ChannelKeyRotation == "on",
		RouteKV:          routeKV,
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go publishQuotaNotices(ctx, warns, rdb, alerts)
	go observe.WatchResponseCacheAlert(ctx, metrics, alerts)
	go gateway.WatchSnapshot(ctx, loader, h, bus, cfg.SnapshotPoll)
	go flushMetrics(ctx, bus, metrics)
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

	log.Printf("gateway listening on %s instance=%s snapshot=%s tokens=%s selector=%s fail_policy=%s failover=%d sticky=%s rotation=%s", cfg.GatewayAddr, instance, cfg.SnapshotURL, cfg.CPInternalURL, cfg.RouteSelector, cfg.RedisFailPolicy, cfg.FailoverMaxAttempts, cfg.StickyRoute, cfg.ChannelKeyRotation)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func openGatewayObjects(cfg appconf.Conf) (store objectstore.Store) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("object store init: %v; image history disabled", rec)
			store = nil
		}
	}()
	if cfg.ObjectStore == "minio" {
		s3 := objectstore.NewS3(cfg.MinioEndpoint, cfg.MinioAccessKey, cfg.MinioSecretKey, cfg.MinioBucket, cfg.MinioUseSSL)
		if err := s3.EnsureBucket(context.Background()); err != nil {
			log.Printf("minio bucket: %v; falling back to local fs", err)
			return objectstore.NewFS(cfg.ObjectFSRoot)
		}
		log.Printf("object store: minio %s", cfg.MinioEndpoint)
		return s3
	}
	log.Printf("object store: fs %s", cfg.ObjectFSRoot)
	return objectstore.NewFS(cfg.ObjectFSRoot)
}

func flushMetrics(ctx context.Context, bus observe.Bus, metrics *observe.Registry) {
	if metrics == nil {
		return
	}
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			bus.PutMetrics(ctx, metrics.Snapshot())
		}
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
