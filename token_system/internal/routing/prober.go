package routing

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"token_system/internal/snapshot"
)

type SnapshotSource interface {
	Get() *snapshot.Snapshot
}

type ProbeConfig struct {
	Interval      time.Duration
	Timeout       time.Duration
	FailThreshold int
	HealthyTTL    time.Duration
}

func NormalizeProbe(cfg ProbeConfig) ProbeConfig {
	if cfg.Interval <= 0 {
		cfg.Interval = 10 * time.Second
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 2 * time.Second
	}
	if cfg.FailThreshold < 1 {
		cfg.FailThreshold = 3
	}
	if cfg.HealthyTTL <= 0 {
		cfg.HealthyTTL = cfg.Interval * 2
		if cfg.HealthyTTL < 15*time.Second {
			cfg.HealthyTTL = 15 * time.Second
		}
	}
	return cfg
}

func ProbeURL(baseURL, healthPath string) string {
	healthPath = strings.TrimSpace(healthPath)
	if strings.HasPrefix(healthPath, "http://") || strings.HasPrefix(healthPath, "https://") {
		return healthPath
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		if healthPath == "" {
			return strings.TrimRight(baseURL, "/") + "/"
		}
		if !strings.HasPrefix(healthPath, "/") {
			healthPath = "/" + healthPath
		}
		return strings.TrimRight(baseURL, "/") + healthPath
	}
	path := healthPath
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return u.Scheme + "://" + u.Host + path
}

func RunProber(ctx context.Context, src SnapshotSource, book Book, cfg ProbeConfig) {
	cfg = NormalizeProbe(cfg)
	client := &http.Client{
		Timeout: cfg.Timeout,
		Transport: &http.Transport{
			MaxIdleConns:        32,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     30 * time.Second,
			DisableKeepAlives:   false,
		},
	}
	run := func() {
		if src == nil || book == nil {
			return
		}
		snap := src.Get()
		if snap == nil {
			return
		}
		seen := map[int64]struct{}{}
		for _, ch := range snap.Channels {
			if ch.ID == 0 {
				continue
			}
			if _, ok := seen[ch.ID]; ok {
				continue
			}
			seen[ch.ID] = struct{}{}
			probeOne(ctx, client, book, ch.ID, ch.BaseURL, ch.HealthPath, cfg)
		}
		for _, routes := range snap.Routes {
			for _, t := range routes {
				if t.ChannelID == 0 {
					continue
				}
				if _, ok := seen[t.ChannelID]; ok {
					continue
				}
				seen[t.ChannelID] = struct{}{}
				probeOne(ctx, client, book, t.ChannelID, t.BaseURL, "", cfg)
			}
		}
		for model, routes := range snap.Routes {
			ids := make([]int64, 0, len(routes))
			for _, t := range routes {
				if p, ok := book.ProbeOf(ctx, t.ChannelID); ok && p.OK {
					ids = append(ids, t.ChannelID)
				} else if !ok {
					ids = append(ids, t.ChannelID)
				}
			}
			_ = book.SetHealthyIDs(ctx, model, ids, cfg.HealthyTTL)
		}
	}
	run()
	t := time.NewTicker(cfg.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run()
		}
	}
}

func probeOne(ctx context.Context, client *http.Client, book Book, id int64, baseURL, healthPath string, cfg ProbeConfig) {
	target := ProbeURL(baseURL, healthPath)
	prev, _ := book.ProbeOf(ctx, id)
	reqCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
	p := Probe{
		ChannelID:        id,
		At:               time.Now(),
		URL:              target,
		ConsecutiveFails: prev.ConsecutiveFails,
	}
	if err != nil {
		p.Error = err.Error()
		p.ConsecutiveFails = prev.ConsecutiveFails + 1
		p.OK = p.ConsecutiveFails < cfg.FailThreshold
		_ = book.SetProbe(ctx, p)
		return
	}
	t0 := time.Now()
	resp, err := client.Do(req)
	p.LatencyMs = time.Since(t0).Milliseconds()
	if err != nil {
		p.Error = err.Error()
		p.ConsecutiveFails = prev.ConsecutiveFails + 1
		p.OK = p.ConsecutiveFails < cfg.FailThreshold
		_ = book.SetProbe(ctx, p)
		return
	}
	_ = resp.Body.Close()
	p.StatusCode = resp.StatusCode
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		p.OK = true
		p.ConsecutiveFails = 0
		_ = book.SetProbe(ctx, p)
		if book != nil {
			book.SeedLatency(ctx, id, p.LatencyMs)
		}
		return
	}
	p.Error = fmt.Sprintf("http %d", resp.StatusCode)
	p.ConsecutiveFails = prev.ConsecutiveFails + 1
	p.OK = p.ConsecutiveFails < cfg.FailThreshold
	_ = book.SetProbe(ctx, p)
	if !p.OK {
		log.Printf("health probe down channel=%d url=%s err=%s", id, target, p.Error)
	}
}
