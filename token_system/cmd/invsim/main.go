// invsim pushes simulated cluster inventory to the compute resource process.
//
//	go run ./cmd/invsim --config configs/invsim.example.yaml
//	go run ./cmd/invsim --config configs/invsim.example.yaml --omit storage
//	go run ./cmd/invsim --config configs/invsim.example.yaml --once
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
	"token_system/internal/invsim"
)

func main() {
	// appconf.Load also reads configs/local.env, so the token the compute
	// process was started with is found here without exporting it by hand.
	defaultToken := appconf.Load().InventoryToken
	var (
		cfgPath  = flag.String("config", "", "YAML file describing the simulated cluster (required)")
		url      = flag.String("url", "", "inventory endpoint; overrides the url in the config (default "+invsim.DefaultURL+")")
		token    = flag.String("token", defaultToken, "bearer token for the inventory endpoint (default: INVENTORY_TOKEN from the environment or configs/local.env)")
		omitFlag = flag.String("omit", "", "comma separated classes to leave out as null: storage, network, gpus")
		interval = flag.Duration("interval", 0, "push interval; overrides the config (default 15s)")
		once     = flag.Bool("once", false, "push one report and exit")
	)
	flag.Parse()
	if *cfgPath == "" {
		fmt.Fprintln(os.Stderr, "invsim: --config is required")
		flag.Usage()
		os.Exit(2)
	}
	cfg, err := invsim.Load(*cfgPath)
	if err != nil {
		log.Fatalf("invsim: %v", err)
	}
	if *url != "" {
		cfg.URL = *url
	}
	if *interval != 0 {
		cfg.Interval = *interval
		if err := cfg.Validate(); err != nil {
			log.Fatalf("invsim: %v", err)
		}
	}
	omit, err := invsim.ParseOmit(*omitFlag)
	if err != nil {
		log.Fatalf("invsim: %v", err)
	}

	release, err := invsim.AcquireLock(cfg.ClusterRef)
	if err != nil {
		log.Fatalf("invsim: %v", err)
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pusher := &invsim.Pusher{URL: cfg.URL, Token: *token}

	if *once {
		if err := pusher.Push(ctx, cfg, omit); err != nil {
			log.Fatalf("invsim: %v", err)
		}
		log.Printf("invsim: pushed once to %s", cfg.URL)
		return
	}
	log.Printf("invsim: cluster=%s url=%s interval=%s omit=%v", cfg.ClusterRef, cfg.URL, cfg.Interval, *omitFlag)
	invsim.Run(ctx, cfg, pusher, omit, log.Printf)
}
