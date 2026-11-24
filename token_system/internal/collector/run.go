package collector

import (
	"context"
	"log"
	"time"
)

// Run collects and, when at least one class succeeded, pushes immediately
// and then every cfg.Interval until ctx ends. A class that failed is omitted
// (the key is absent, never []). A round where every class failed is not
// pushed. Nothing is cached or resent.
func Run(ctx context.Context, cfg Config, src Sources, token string, logf func(format string, args ...any)) {
	if logf == nil {
		logf = log.Printf
	}
	pusher := &Pusher{URL: cfg.URL, Token: token}
	tick := func() {
		body, round, err := Collect(ctx, cfg.ClusterRef, cfg.ModelMap, src)
		if !round.Post() {
			if ctx.Err() == nil {
				logf("collect failed: %v", err)
			}
			return
		}
		if ctx.Err() == nil {
			if round.GPUErr != nil {
				logf("gpu collect failed: %v", round.GPUErr)
			}
			if round.StorageErr != nil {
				logf("storage collect failed: %v", round.StorageErr)
			}
			if round.NetworkErr != nil {
				logf("network collect failed: %v", round.NetworkErr)
			}
		}
		if err := pusher.Push(ctx, body); err != nil {
			if ctx.Err() == nil {
				logf("push failed: %v", err)
			}
			return
		}
		logf("pushed cluster=%s gpus=%d storage=%d network=%d", cfg.ClusterRef, round.GPUs, round.Storage, round.Network)
	}
	tick()
	t := time.NewTicker(cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			tick()
		}
	}
}
