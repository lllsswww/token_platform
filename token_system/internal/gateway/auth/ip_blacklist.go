package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// StoreIPBlacklist adapts a Match(ip) bool source (e.g. store.Store) for gateway auth.
type StoreIPBlacklist struct {
	Store interface{ Match(ip string) bool }
}

func (s StoreIPBlacklist) Blocked(_ context.Context, ip string) bool {
	if s.Store == nil {
		return false
	}
	return s.Store.Match(ip)
}

// FuncIPBlacklist adapts a function to IPBlacklist.
type FuncIPBlacklist func(ctx context.Context, ip string) bool

func (f FuncIPBlacklist) Blocked(ctx context.Context, ip string) bool {
	if f == nil {
		return false
	}
	return f(ctx, ip)
}

// HTTPIPBlacklist loads active CIDRs from control plane and matches in process.
// Cache refreshes on TTL (default 5s) so gateway does not hit CP on every request.
type HTTPIPBlacklist struct {
	BaseURL string
	Client  *http.Client
	TTL     time.Duration
	Path    string

	mu        sync.Mutex
	cidrs     []string
	fetchedAt time.Time
}

func NewHTTPIPBlacklist(baseURL string) *HTTPIPBlacklist {
	return &HTTPIPBlacklist{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Client:  &http.Client{Timeout: 3 * time.Second},
		TTL:     5 * time.Second,
		Path:    "/internal/v1/ip-blacklist",
	}
}

func (h *HTTPIPBlacklist) Blocked(ctx context.Context, ip string) bool {
	if h == nil || h.BaseURL == "" {
		return false
	}
	return ipDenied(ip, h.activeCIDRs(ctx))
}

func (h *HTTPIPBlacklist) activeCIDRs(ctx context.Context) []string {
	ttl := h.TTL
	if ttl <= 0 {
		ttl = 5 * time.Second
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cidrs != nil && time.Since(h.fetchedAt) < ttl {
		return h.cidrs
	}
	cidrs, err := h.fetch(ctx)
	if err != nil {
		if h.cidrs != nil {
			return h.cidrs
		}
		return nil
	}
	h.cidrs = cidrs
	h.fetchedAt = time.Now()
	return h.cidrs
}

func (h *HTTPIPBlacklist) fetch(ctx context.Context) ([]string, error) {
	client := h.Client
	if client == nil {
		client = http.DefaultClient
	}
	path := h.Path
	if path == "" {
		path = "/internal/v1/ip-blacklist"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.BaseURL+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ip-blacklist status=%d", resp.StatusCode)
	}
	var out struct {
		CIDRs []string `json:"cidrs"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	if out.CIDRs == nil {
		out.CIDRs = []string{}
	}
	return out.CIDRs, nil
}

func ipDenied(ip string, cidrs []string) bool {
	if len(cidrs) == 0 {
		return false
	}
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return false
	}
	for _, raw := range cidrs {
		if cidrContains(parsed, raw) {
			return true
		}
	}
	return false
}
