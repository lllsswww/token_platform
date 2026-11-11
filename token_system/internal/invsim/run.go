package invsim

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"
)

// Pusher sends reports to the compute resource process.
type Pusher struct {
	URL    string
	Token  string
	Client *http.Client
}

// Push builds a new report and posts it once.
func (p *Pusher) Push(ctx context.Context, c Config, omit Omit) error {
	body, err := json.Marshal(Build(c, omit))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if t := strings.TrimSpace(p.Token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("inventory endpoint answered %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

// Run pushes immediately and then every c.Interval until ctx ends. A failed push
// is logged and retried on the next tick; nothing is queued or resent, so the
// next report is always built from scratch.
func Run(ctx context.Context, c Config, p *Pusher, omit Omit, logf func(format string, args ...any)) {
	if logf == nil {
		logf = log.Printf
	}
	push := func() {
		if err := p.Push(ctx, c, omit); err != nil {
			if ctx.Err() == nil {
				logf("push failed: %v", err)
			}
			return
		}
		logf("pushed cluster=%s gpus=%s storage=%s network=%s", c.ClusterRef,
			sent(!omit[OmitGPUs] && len(c.GPUs) > 0), sent(!omit[OmitStorage] && len(c.Storage) > 0), sent(!omit[OmitNetwork] && len(c.Network) > 0))
	}
	push()
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			push()
		}
	}
}

func sent(v bool) string {
	if v {
		return "sent"
	}
	return "null"
}

// AcquireLock enforces "one simulator per cluster at a time" on this machine: a
// second process for the same cluster_ref fails to bind the same loopback port.
// The operating system frees the port when the process dies, so there is no
// stale lock file to clean up. It cannot see simulators on other machines.
func AcquireLock(cluster string) (release func(), err error) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(cluster))
	addr := fmt.Sprintf("127.0.0.1:%d", 41000+h.Sum32()%2000)
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("another invsim for cluster %q seems to be running (cannot bind %s): %w", cluster, addr, err)
	}
	return func() { _ = l.Close() }, nil
}
