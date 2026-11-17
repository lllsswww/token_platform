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

	"token_system/internal/appconf"
	"token_system/internal/compute"
	"token_system/internal/inventory"
	"token_system/internal/store"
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
	if err := st.SeedCompute(); err != nil {
		log.Fatalf("compute seed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	nodeGPU := cfg.GPUAllocation == "node"
	book := &inventory.DB{SQL: st.DB, NodeGPU: nodeGPU}
	alloc := &compute.Local{Book: st, Nodes: book, NodeMode: nodeGPU}
	log.Printf("GPU allocation: %s", cfg.GPUAllocation)
	reporter := &compute.Reporter{
		Book:     st,
		Meter:    compute.NewMeterClient(cfg.MeteringURL),
		Lookup:   st,
		Interval: cfg.ComputeSampleInterval,
	}
	go reporter.Run(ctx)

	reaper := &compute.IdleReaper{
		Book:     st,
		Alloc:    alloc,
		Guard:    st,
		Interval: 30 * time.Second,
	}
	go reaper.Run(ctx)

	api := &compute.HTTPAPI{
		Alloc:     alloc,
		Book:      st,
		Reporter:  reporter,
		Cluster:   "local",
		Inventory: book,

		InventoryToken:       cfg.InventoryToken,
		InventoryAllowUnauth: cfg.InventoryAllowUnauth,
	}
	switch {
	case cfg.InventoryToken != "":
		log.Printf("inventory endpoint /v1/inventory requires a bearer token")
	case cfg.InventoryAllowUnauth:
		log.Printf("WARNING: INVENTORY_ALLOW_UNAUTH=true and INVENTORY_TOKEN is empty: /v1/inventory accepts anonymous reports (development only)")
	default:
		log.Printf("INVENTORY_TOKEN is not set: /v1/inventory rejects every request (set INVENTORY_TOKEN, or INVENTORY_ALLOW_UNAUTH=true for local development)")
	}
	hs := &http.Server{
		Addr:              cfg.ComputeAddr,
		Handler:           api.Mux(),
		ReadHeaderTimeout: 8 * time.Second,
	}
	go func() {
		<-ctx.Done()
		sh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = hs.Shutdown(sh)
	}()
	log.Printf("compute resource listening on %s sample=%s metering=%s (no accounts)", cfg.ComputeAddr, cfg.ComputeSampleInterval, cfg.MeteringURL)
	if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
