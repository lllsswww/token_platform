package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"token_system/internal/ai"
	"token_system/internal/appconf"
	"token_system/internal/objectstore"
	"token_system/internal/observe"
	"token_system/internal/store"
	"token_system/internal/tokenstore"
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
	if err := st.SeedAI(); err != nil {
		log.Fatalf("ai seed: %v", err)
	}

	objects := openObjects(cfg)
	var tracer *observe.Tracer
	if rdb, err := tokenstore.TryRedisAuth(cfg.RedisAddr, cfg.RedisPassword); err != nil {
		log.Printf("trace steps: redis unavailable (%v); answers still return", err)
	} else {
		defer rdb.Close()
		tracer = &observe.Tracer{RDB: rdb, TTL: observe.TraceTTL}
		log.Printf("trace steps: redis %s", cfg.RedisAddr)
	}
	svc := &ai.Service{
		Store:           st,
		Objects:         objects,
		Embedder:        ai.HashEmbedder{},
		Vectors:         ai.SQLVectors{Store: st},
		Gateway:         ai.NewGateway(cfg.AIGatewayURL, cfg.AIInternalKey),
		ChatModel:       cfg.AIChatModel,
		DefaultMaxSteps: cfg.AIDefaultMaxSteps,
		Tracer:          tracer,
	}
	svc.Tools = &ai.Registry{Store: st}

	api := &ai.HTTPAPI{Svc: svc}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	hs := &http.Server{
		Addr:              cfg.AIHTTPAddr,
		Handler:           api.Mux(),
		ReadHeaderTimeout: 8 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
	}()
	log.Printf("ai platform listening on %s gateway=%s chat_model=%s (no accounts)", cfg.AIHTTPAddr, cfg.AIGatewayURL, cfg.AIChatModel)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func openObjects(cfg appconf.Conf) objectstore.Store {
	if cfg.ObjectStore == "minio" {
		s3 := objectstore.NewS3(cfg.MinioEndpoint, cfg.MinioAccessKey, cfg.MinioSecretKey, cfg.MinioBucket, cfg.MinioUseSSL)
		if err := s3.EnsureBucket(context.Background()); err != nil {
			log.Printf("minio bucket: %v; falling back to local fs", err)
			return objectstore.NewFS(cfg.ObjectFSRoot)
		}
		log.Printf("object store: minio %s bucket=%s", cfg.MinioEndpoint, cfg.MinioBucket)
		return s3
	}
	log.Printf("object store: fs %s", cfg.ObjectFSRoot)
	return objectstore.NewFS(cfg.ObjectFSRoot)
}
