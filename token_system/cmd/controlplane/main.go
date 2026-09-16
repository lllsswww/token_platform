package main

import (
	"context"
	"log"
	"net/http"

	"token_system/internal/appconf"
	"token_system/internal/auth"
	"token_system/internal/billing"
	"token_system/internal/compute"
	"token_system/internal/controlplane"
	"token_system/internal/routing"
	"token_system/internal/secret"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
	"token_system/internal/usage"

	"github.com/redis/go-redis/v9"
)

func main() {
	cfg := appconf.Load()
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
	sealer, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	sessions := auth.SessionStore(auth.NewMemoryStore(cfg.SessionTTL))
	var cache tokenstore.Cache
	var rdb *redis.Client
	rdb, err = tokenstore.TryRedis(cfg.RedisAddr)
	if err != nil {
		log.Printf("token cache: redis unavailable (%v); revoke still hits DB on next lookup", err)
		log.Printf("admin session: in-memory store")
		rdb = nil
	} else {
		cache = tokenstore.NewRedisCache(rdb, cfg.TokenCacheTTL, cfg.TokenRevokedTTL)
		sessions = auth.NewRedisStore(rdb, cfg.SessionTTL)
		log.Printf("token cache: redis %s", cfg.RedisAddr)
		log.Printf("admin session: redis %s", cfg.RedisAddr)
		defer rdb.Close()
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

	srv := &controlplane.Server{
		Store:         st,
		Sealer:        sealer,
		WebDist:       cfg.WebDist,
		Tokens:        tokenstore.NewInvalidator(cache),
		Auth:          auth.NewLocal(st),
		Sessions:      sessions,
		Redis:         rdb,
		LimitCombine:  cfg.LimitCombine,
		Routing:       routeBook,
		RouteSelector: cfg.RouteSelector,
		KafkaBrokers:  kafkaBrokers,
		KafkaTopic:    cfg.KafkaTopic,
		KafkaGroup:    cfg.KafkaGroup,
		Producer:      producer,
		Billing:       billing.NewClient(cfg.BillingRPCURL),
		Compute:       compute.NewClient(cfg.ComputeURL),
	}
	log.Printf("control plane listening on %s combine=%s selector=%s kafka=%v", cfg.ControlPlaneAddr, cfg.LimitCombine, cfg.RouteSelector, kafkaBrokers)
	if err := http.ListenAndServe(cfg.ControlPlaneAddr, srv.Engine()); err != nil {
		log.Fatal(err)
	}
}
