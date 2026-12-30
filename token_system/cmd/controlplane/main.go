package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"token_system/internal/ai"
	"token_system/internal/alipay"
	"token_system/internal/appconf"
	"token_system/internal/auth"
	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/clustertask"
	"token_system/internal/compute"
	"token_system/internal/controlplane"
	"token_system/internal/inventory"
	"token_system/internal/notify"
	"token_system/internal/objectstore"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/secret"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/redis/go-redis/v9"
)

func main() {
	cfg := appconf.Load()
	if cfg.GatewayRouteErr != nil {
		log.Fatalf("gateway route: %v", cfg.GatewayRouteErr)
	}
	st, err := store.Open(cfg.MySQLDSN)
	if err != nil {
		log.Fatalf("mysql: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		log.Fatalf("migrate: %v", err)
	}
	hash := ""
	n, err := st.CountAdminUsers()
	if err != nil {
		log.Fatalf("iam: %v", err)
	}
	if n == 0 {
		hash, err = auth.HashPassword(cfg.AdminBootstrapPassword)
		if err != nil {
			log.Fatalf("bootstrap password: %v", err)
		}
	}
	if err := st.SeedIAM(hash); err != nil {
		log.Fatalf("iam seed: %v", err)
	}
	if err := st.SeedCompute(); err != nil {
		log.Fatalf("compute seed: %v", err)
	}
	if err := st.SeedAI(); err != nil {
		log.Fatalf("ai seed: %v", err)
	}
	catStore := catalog.NewStore(st.DB)
	if err := catStore.SeedCatalog(); err != nil {
		log.Fatalf("catalog seed: %v", err)
	}
	cat := catalog.NewService(catStore)
	book := &inventory.DB{SQL: st.DB, NodeGPU: cfg.GPUAllocation == "node"}
	cat.Storage = catalog.ObservedStorage{Book: book}
	cat.Network = catalog.ObservedNetwork{Book: book}
	cat.Inventory = book
	cat.InventorySource = cfg.InventorySource
	cat.NodeGPU = cfg.GPUAllocation == "node"
	log.Printf("inventory source for storage/network stock: %s; GPU allocation: %s", cfg.InventorySource, cfg.GPUAllocation)
	agents := clustertask.NewSQL(st.DB)
	if cfg.ProvisionExecutor == "agent" {
		cat.Tasks = agents
		cat.TaskWait = cfg.ProvisionTaskWait
		wait := cfg.ProvisionTaskWait
		if wait <= 0 {
			wait = clustertask.DefaultDeadline
		}
		log.Printf("provision executor: agent (task wait %s)", wait)
	} else {
		log.Printf("provision executor: local")
	}
	mailer := &controlplane.FakeMailer{}
	notes := notify.New(st.DB, mailer, cfg.NotifyFeishuURL)
	cat.Notices = notes
	cat.Compute = catalog.ComputeClientAlloc{Client: compute.NewClient(cfg.ComputeURL)}
	billCLI := billing.NewClient(cfg.BillingRPCURL)
	cat.Billing = catalog.ChargeFunc(func(ctx context.Context, in catalog.DirectChargeReq) error {
		var out map[string]any
		return billCLI.Post(ctx, "/internal/v1/charges", map[string]any{
			"tenant_id":     in.TenantID,
			"request_id":    in.RequestID,
			"sku_code":      in.SKUCode,
			"kind":          in.Kind,
			"amount":        in.Amount.StringFixed(8),
			"price_version": in.PriceVersion,
			"strict":        in.Strict,
			"cash_only":     in.CashOnly,
		}, &out)
	})
	cat.Credits = catalog.GrantFunc(func(ctx context.Context, in catalog.GrantWalletReq) error {
		var out map[string]any
		return billCLI.Post(ctx, "/internal/v1/credits", map[string]any{
			"tenant_id": in.TenantID,
			"kind":      in.Kind,
			"bundle_id": in.BundleID,
			"order_no":  in.OrderNo,
			"remaining": in.Remaining.StringFixed(8),
			"currency":  in.Currency,
			"expire_at": in.ExpireAt.Format(time.RFC3339Nano),
		}, &out)
	})
	sealer, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	sessions := auth.SessionStore(auth.NewMemoryStore(cfg.SessionTTL))
	states := auth.StateStore(auth.NewMemoryStateStore(10 * time.Minute))
	var cache tokenstore.Cache
	var rdb *redis.Client
	rdb, err = tokenstore.TryRedisAuth(cfg.RedisAddr, cfg.RedisPassword)
	if err != nil {
		log.Printf("token cache: redis unavailable (%v); revoke still hits DB on next lookup", err)
		log.Printf("admin session: in-memory store")
		rdb = nil
	} else {
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		sessions = auth.NewRedisStore(rdb, cfg.SessionTTL)
		states = auth.NewRedisStateStore(rdb, 10*time.Minute)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		log.Printf("admin session: redis %s", cfg.RedisAddr)
		defer rdb.Close()
	}

	authSvc := auth.NewService(st, cfg.AuthLocalEnabled)
	authSvc.Resolver = sealer
	authSvc.States = states
	authSvc.PublicBase = cfg.AuthPublicBase

	var testIdP *auth.TestIdP
	if cfg.AuthTestIdP {
		issuer := strings.TrimRight(cfg.AuthPublicBase, "/") + "/internal/oidc-test"
		secretPlain := "token-ops-test-idp-secret"
		ref, err := sealer.Seal(secretPlain)
		if err != nil {
			log.Fatalf("test idp secret: %v", err)
		}
		if _, err := st.SeedTestIdP("测试 IdP", issuer, "token-ops", ref, cfg.AuthSSORedirect, "ops_readonly"); err != nil {
			log.Fatalf("test idp seed: %v", err)
		}
		testIdP, err = auth.NewTestIdP(issuer, "token-ops", secretPlain)
		if err != nil {
			log.Fatalf("test idp: %v", err)
		}
		log.Printf("auth test IdP: %s  default_role=ops_readonly", issuer)
	}

	var routeBook routing.Book
	if rdb != nil {
		routeBook = routing.NewRedisBook(rdb)
	}

	kafkaBrokers := usage.ParseBrokers(cfg.KafkaBrokers)
	var producer usage.Emitter
	if len(kafkaBrokers) > 0 {
		if err := usage.EnsureTopics(context.Background(), kafkaBrokers, cfg.KafkaTopic, cfg.KafkaDLTTopic); err != nil {
			log.Printf("kafka topics: %v", err)
		}
		ke, err := usage.NewKafkaEmitter(kafkaBrokers, cfg.KafkaTopic)
		if err != nil {
			log.Printf("kafka producer: %v", err)
		} else {
			producer = ke
			defer ke.Close()
		}
	}

	bus := observe.Bus{RDB: rdb}
	alerts := &observe.Alerts{RDB: rdb}
	tracer := &observe.Tracer{RDB: rdb, TTL: observe.TraceTTL}

	srv := &controlplane.Server{
		Store:          st,
		Sealer:         sealer,
		Resolver:       sealer,
		WebDist:        cfg.WebDist,
		Tokens:         tokenstore.NewInvalidator(cache),
		Auth:           authSvc,
		Sessions:       sessions,
		PublicBase:     cfg.AuthPublicBase,
		PortalHost:     cfg.PortalHost,
		ConsoleHost:    cfg.ConsoleHost,
		AllowedOrigins: controlplane.ParseAllowedOrigins(cfg.CPAllowedOrigins),
		TestIdP:        testIdP,
		Redis:          rdb,
		LimitCombine:   cfg.LimitCombine,
		Routing:        routeBook,
		RouteSelector:  cfg.RouteSelector,
		KafkaBrokers:   kafkaBrokers,
		KafkaTopic:     cfg.KafkaTopic,
		KafkaGroup:     cfg.KafkaGroup,
		Producer:       producer,
		Billing:        billCLI,
		Compute:        compute.NewClient(cfg.ComputeURL),
		AI:             ai.NewClient(httpBase(cfg.AIHTTPAddr)),
		Objects:        openControlObjects(cfg),
		Signer:         objectstore.Signer{Secret: []byte(cfg.LocalSecretKey)},
		Catalog:        cat,
		Observe:        bus,
		Alerts:         alerts,
		Tracer:         tracer,
		KafkaLagAlert:  cfg.KafkaLagAlert,
		NodeGPU:        cfg.GPUAllocation == "node",
		Agents:         agents,
		AlertRules: controlplane.AlertThresholds{
			ProvisioningStuck: cfg.AlertProvisioningStuck,
			CapacityPct:       cfg.CapacityAlertPct,
			InventoryStale:    cfg.InventoryStaleAlert,
			LowSellablePct:    cfg.InventoryLowSellable,
			KYCBacklog:        cfg.KYCBacklogAlert,
		},
		FailPolicy:           cfg.RedisFailPolicy,
		RotateGrace:          cfg.TokenRotateGrace,
		PendingAllowed:       cfg.TokenPendingAllowed,
		PublicAPI:            controlplane.ParsePublicAPI(cfg.PublicAPI),
		RequireVerifiedEmail: cfg.PortalRequireVerifiedEmail,
		ExposeVerifyToken:    cfg.PortalExposeVerifyToken,
		AgreementVersion:     cfg.PortalAgreementVersion,
		AgreementURL:         cfg.PortalAgreementURL,
		DisableLocalRegister: !cfg.AuthLocalEnabled,
		FaceCallbackToken:    cfg.FaceCallbackToken,
		Face:                 openFaceClient(cfg),
		FaceReturnURL:        cfg.AlipayFaceReturnURL,
		KYCPayeeName:         cfg.KYCPayeeName,
		KYCPayeeBank:         cfg.KYCPayeeBank,
		KYCPayeeAccount:      cfg.KYCPayeeAccount,
		Mailer:               mailer,
		Notes:                notes,
		ReauthTTL:            cfg.ReauthTTL,
		ReauthEnforce:        cfg.ReauthEnforce,
		LiteLLMBaseURL:       cfg.LiteLLMBaseURL,
		LiteLLMTimeoutMs:     cfg.LiteLLMTimeoutMs,
		FailoverMaxAttempts:  cfg.FailoverMaxAttempts,
		StickyRoute:          cfg.StickyRoute,
		ResponseCacheMode:    cfg.ResponseCacheMode,
		KeyRotation:          cfg.ChannelKeyRotation == "on",
		ProvisionSSEInterval: controlplane.ParseProvisionSSEInterval(cfg.ProvisionSSEInterval),
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	if cfg.ProvisionExecutor == "agent" {
		go cat.RunAgentDriver(ctx)
	}
	go notes.Run(ctx, rdb)
	go srv.RunObserve(ctx)
	go srv.RunExports(ctx)
	log.Printf("notify: inbox worker feishu=%t", cfg.NotifyFeishuURL != "")
	log.Printf("control plane listening on %s combine=%s selector=%s kafka=%v fail_policy=%s", cfg.ControlPlaneAddr, cfg.LimitCombine, cfg.RouteSelector, kafkaBrokers, cfg.RedisFailPolicy)
	log.Printf("cluster agent gateway on /agent/v1 (bearer token; mTLS is not enabled)")
	sseEvery := srv.ProvisionSSEInterval
	if sseEvery == 0 {
		sseEvery = controlplane.DefaultProvisionSSEInterval
	}
	if sseEvery < 0 {
		log.Printf("provisioning events: disabled (PROVISION_SSE_INTERVAL=0); the console keeps polling")
	} else {
		log.Printf("provisioning events: every %s", sseEvery)
	}
	if err := http.ListenAndServe(cfg.ControlPlaneAddr, srv.Engine()); err != nil {
		log.Fatal(err)
	}
}

func openFaceClient(cfg appconf.Conf) *alipay.Client {
	client, err := alipay.NewFaceClient(cfg.AlipayAppID, cfg.AlipayPrivateKey, cfg.AlipayPublicKey, cfg.AlipayGateway)
	if err != nil {
		log.Fatal(err)
	}
	if client != nil {
		log.Printf("kyc face: alipay")
	}
	return client
}

func openControlObjects(cfg appconf.Conf) objectstore.Store {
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

func httpBase(addr string) string {
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return addr
	}
	return "http://" + addr
}
