package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"token_system/internal/appconf"
	"token_system/internal/gateway"
	"token_system/internal/gateway/configloader"
	"token_system/internal/gateway/forward"
	"token_system/internal/gateway/holder"
	"token_system/internal/gateway/routepicker"
	"token_system/internal/secret"

	"github.com/gin-gonic/gin"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	cfg := appconf.Load()
	resolver, err := secret.NewLocalAES(cfg.LocalSecretKey)
	if err != nil {
		log.Fatalf("secret: %v", err)
	}

	h := holder.New()
	loader := configloader.NewHTTP(cfg.SnapshotURL, resolver)
	fwd := forward.New(cfg.UpstreamTimeout)
	engine := gateway.NewEngine(h, routepicker.FirstEnabled{}, fwd)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go gateway.PollSnapshot(ctx, loader, h, cfg.SnapshotPoll)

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

	log.Printf("gateway listening on %s snapshot=%s", cfg.GatewayAddr, cfg.SnapshotURL)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
