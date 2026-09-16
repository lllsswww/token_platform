package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"token_system/internal/appconf"
	"token_system/internal/compute"
	"token_system/internal/inference"
)

func main() {
	cfg := appconf.Load()
	cli := compute.NewClient(cfg.ComputeURL)
	models := splitCSV(cfg.InferenceModels)
	allocated := make([]string, 0, len(models))
	for _, model := range models {
		inst, err := cli.Allocate(context.Background(), model, compute.Hints{GPUCount: 1})
		if err != nil {
			log.Printf("inference allocate %s: %v", model, err)
			continue
		}
		allocated = append(allocated, inst.InstanceID)
		log.Printf("inference resident replica model=%s instance=%s status=%s", model, inst.InstanceID, inst.Status)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := &inference.Server{
		Backend: cfg.InferenceBackend,
		Compute: cli,
		Timeout: cfg.UpstreamTimeout,
	}
	hs := &http.Server{
		Addr:              cfg.InferenceAddr,
		Handler:           srv.Mux(),
		ReadHeaderTimeout: 8 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
		for _, id := range allocated {
			if _, err := cli.Release(context.Background(), id); err != nil {
				log.Printf("inference release %s: %v", id, err)
			}
		}
	}()
	log.Printf("inference listening on %s backend=%s compute=%s (no accounts)", cfg.InferenceAddr, cfg.InferenceBackend, cfg.ComputeURL)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
