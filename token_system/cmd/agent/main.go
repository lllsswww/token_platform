package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"token_system/internal/agentrun"
	"token_system/internal/collector"
	"token_system/internal/gpuwork"
)

// agent runs inside one cluster. It claims gpu.deploy and gpu.release from
// the platform and creates or deletes a vLLM Deployment and Service in the
// tenant namespace. It does not read a kubeconfig from the platform.
//
//	go run ./cmd/agent --config configs/agent.example.yaml --token <cluster token> --once
func main() {
	cfgPath := flag.String("config", "", "YAML file for this cluster (required)")
	token := flag.String("token", "", "bearer token enrolled for this cluster")
	owner := flag.String("owner", "agent", "lease owner reported with each claim")
	once := flag.Bool("once", false, "claim at most one task, then exit")
	every := flag.Duration("interval", 0, "pause between claims when not --once (default 2s)")
	flag.Parse()
	if *cfgPath == "" || *token == "" {
		log.Fatal("agent: --config and --token are required")
	}
	cfg, err := agentrun.Load(*cfgPath)
	if err != nil {
		log.Fatalf("agent: %v", err)
	}
	base, kubeToken, httpClient, err := collector.DialKube(cfg.Kubeconfig)
	if err != nil {
		log.Fatalf("agent: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("agent: cluster=%s platform=%s image=%s", cfg.ClusterRef, cfg.PlatformURL, cfg.VLLMImage)
	if err := agentrun.Run(ctx, agentrun.Options{
		BaseURL:  cfg.PlatformURL,
		Token:    *token,
		Owner:    *owner,
		Once:     *once,
		Interval: *every,
		Kube:     &gpuwork.Client{Base: base, Token: kubeToken, HTTP: httpClient},
		Template: cfg.Template(),
		Log:      log.Printf,
	}); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
