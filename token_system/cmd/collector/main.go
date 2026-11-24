// collector reads DCGM from Prometheus and Node/Pod from Kubernetes, then
// pushes gpus[] to the compute process. When the config has a vast or ufm
// block it also GETs VAST capacity and quotas, and UFM port telemetry, and
// adds one storage target and one network target. A class that fails is
// left out of the body (the key is absent, never []). The example config
// leaves those blocks out, so a run without them still sends only gpus.
//
//	go run ./cmd/collector --config configs/collector.example.yaml --once
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"token_system/internal/appconf"
	"token_system/internal/collector"
)

func main() {
	defaultToken := appconf.Load().InventoryToken
	var (
		cfgPath  = flag.String("config", "", "YAML file for this cluster (required)")
		url      = flag.String("url", "", "inventory endpoint; overrides the url in the config (default "+collector.DefaultURL+")")
		token    = flag.String("token", defaultToken, "bearer token for the inventory endpoint (default: INVENTORY_TOKEN from the environment or configs/local.env)")
		interval = flag.Duration("interval", 0, "push interval; overrides the config (default 15s)")
		once     = flag.Bool("once", false, "collect and push one report, then exit")
	)
	flag.Parse()
	if *cfgPath == "" {
		fmt.Fprintln(os.Stderr, "collector: --config is required")
		flag.Usage()
		os.Exit(2)
	}
	cfg, err := collector.Load(*cfgPath)
	if err != nil {
		log.Fatalf("collector: %v", err)
	}
	if *url != "" {
		cfg.URL = *url
	}
	if *interval != 0 {
		cfg.Interval = *interval
		if err := cfg.Validate(); err != nil {
			log.Fatalf("collector: %v", err)
		}
	}
	sources, err := collector.Open(cfg)
	if err != nil {
		log.Fatalf("collector: %v", err)
	}
	release, err := collector.AcquireLock(cfg.ClusterRef)
	if err != nil {
		log.Fatalf("collector: %v", err)
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *once {
		body, round, err := collector.Collect(ctx, cfg.ClusterRef, cfg.ModelMap, sources)
		if !round.Post() {
			log.Fatalf("collector: nothing to push: %v", err)
		}
		if round.GPUErr != nil {
			log.Printf("collector: gpu collect failed: %v", round.GPUErr)
		}
		if round.StorageErr != nil {
			log.Printf("collector: storage collect failed: %v", round.StorageErr)
		}
		if round.NetworkErr != nil {
			log.Printf("collector: network collect failed: %v", round.NetworkErr)
		}
		if err := (&collector.Pusher{URL: cfg.URL, Token: *token}).Push(ctx, body); err != nil {
			log.Fatalf("collector: %v", err)
		}
		log.Printf("collector: pushed once to %s gpus=%d storage=%d network=%d", cfg.URL, round.GPUs, round.Storage, round.Network)
		return
	}
	log.Printf("collector: cluster=%s url=%s interval=%s prometheus=%s vast=%t ufm=%t", cfg.ClusterRef, cfg.URL, cfg.Interval, cfg.PrometheusURL, cfg.VAST != nil, cfg.UFM != nil)
	collector.Run(ctx, cfg, sources, *token, log.Printf)
}
