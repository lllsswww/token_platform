package observe

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Snapshot struct {
	Requests  int64                    `json:"requests"`
	Errors    int64                    `json:"errors"`
	Status429 int64                    `json:"status_429"`
	Rejects   map[string]int64         `json:"rejects,omitempty"`
	QPS       float64                  `json:"qps"`
	ErrorRate float64                  `json:"error_rate"`
	P99MS     int64                    `json:"p99_ms"`
	UpdatedAt string                   `json:"updated_at"`
	Instance  string                   `json:"instance,omitempty"`
	RedisFail int64                    `json:"redis_fail"`
	WindowSec int64                    `json:"window_sec"`
	Forward   map[string]ForwardSample `json:"forward,omitempty"`
	Cache     CacheSnapshot            `json:"response_cache,omitempty"`
}

// CacheSnapshot is the response-cache counters. Labels stay path and reason.
type CacheSnapshot struct {
	Lookup       map[string]int64 `json:"lookup,omitempty"`
	Hit          map[string]int64 `json:"hit,omitempty"`
	Miss         map[string]int64 `json:"miss,omitempty"`
	Store        map[string]int64 `json:"store,omitempty"`
	Coalesce     map[string]int64 `json:"coalesce,omitempty"`
	Bypass       map[string]int64 `json:"bypass,omitempty"`
	Errors       int64            `json:"errors"`
	Blocked      int64            `json:"blocked"`
	DeleteErrors int64            `json:"delete_errors"`
}

// ForwardSample is forwarded-request count and latency for one adapter.
// Empty adapter is reported as "direct".
type ForwardSample struct {
	Count int64 `json:"count"`
	SumMS int64 `json:"sum_ms"`
}

type Registry struct {
	Instance string

	reqs      atomic.Int64
	errs      atomic.Int64
	r429      atomic.Int64
	redisFail atomic.Int64

	mu       sync.Mutex
	rejects  map[string]int64
	forward  map[string]ForwardSample
	lat      []int64
	latPos   int
	winStart time.Time
	winCount int64

	cacheLookup   map[string]int64
	cacheHit      map[string]int64
	cacheMiss     map[string]int64
	cacheStore    map[string]int64
	cacheCoalesce map[string]int64
	cacheBypass   map[string]int64
	cacheErr      atomic.Int64
	cacheBlocked  atomic.Int64
	cacheDelErr   atomic.Int64
}

func NewRegistry(instance string) *Registry {
	return &Registry{
		Instance: instance,
		rejects:  map[string]int64{},
		lat:      make([]int64, 0, 2048),
		winStart: time.Now(),
	}
}

func (r *Registry) Observe(status int, latencyMS int64, gate string) {
	if r == nil {
		return
	}
	r.reqs.Add(1)
	if status >= 400 {
		r.errs.Add(1)
	}
	if status == 429 {
		r.r429.Add(1)
	}
	if gate != "" && status >= 400 {
		r.mu.Lock()
		r.rejects[gate]++
		r.mu.Unlock()
	}
	if latencyMS < 0 {
		latencyMS = 0
	}
	r.mu.Lock()
	if len(r.lat) < 2048 {
		r.lat = append(r.lat, latencyMS)
	} else {
		r.lat[r.latPos%len(r.lat)] = latencyMS
		r.latPos++
	}
	now := time.Now()
	if now.Sub(r.winStart) > time.Minute {
		r.winStart = now
		r.winCount = 0
	}
	r.winCount++
	r.mu.Unlock()
}

func (r *Registry) ObserveForward(adapter string, latencyMS int64) {
	if r == nil {
		return
	}
	name := forwardAdapter(adapter)
	if latencyMS < 0 {
		latencyMS = 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.forward == nil {
		r.forward = map[string]ForwardSample{}
	}
	cur := r.forward[name]
	cur.Count++
	cur.SumMS += latencyMS
	r.forward[name] = cur
}

func forwardAdapter(adapter string) string {
	adapter = strings.TrimSpace(strings.ToLower(adapter))
	if adapter == "" {
		return "direct"
	}
	var b strings.Builder
	for _, r := range adapter {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "direct"
	}
	return b.String()
}

func (r *Registry) RedisFail() {
	if r != nil {
		r.redisFail.Add(1)
	}
}

func (r *Registry) addCache(dst *map[string]int64, key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if *dst == nil {
		*dst = map[string]int64{}
	}
	(*dst)[key]++
}

func (r *Registry) ResponseCacheLookup(path string) {
	r.addCache(&r.cacheLookup, cachePath(path))
}

func (r *Registry) ResponseCacheHit(path string) {
	r.addCache(&r.cacheHit, cachePath(path))
}

func (r *Registry) ResponseCacheMiss(path string) {
	r.addCache(&r.cacheMiss, cachePath(path))
}

func (r *Registry) ResponseCacheStore(path string) {
	r.addCache(&r.cacheStore, cachePath(path))
}

func (r *Registry) ResponseCacheCoalesce(path string) {
	r.addCache(&r.cacheCoalesce, cachePath(path))
}

func (r *Registry) ResponseCacheBypass(path, reason string) {
	if reason == "" {
		return
	}
	r.addCache(&r.cacheBypass, cachePath(path)+"\x00"+reason)
}

func (r *Registry) ResponseCacheError() {
	if r != nil {
		r.cacheErr.Add(1)
	}
}

func (r *Registry) ResponseCacheErrors() int64 {
	if r == nil {
		return 0
	}
	return r.cacheErr.Load()
}

func (r *Registry) ResponseCacheBlocked() {
	if r != nil {
		r.cacheBlocked.Add(1)
	}
}

func (r *Registry) ResponseCacheDeleteError() {
	if r != nil {
		r.cacheDelErr.Add(1)
	}
}

func cachePath(path string) string {
	switch path {
	case "/v1/embeddings", "/v1/chat/completions", "/v1/completions":
		return path
	default:
		return "-"
	}
}

func copyCounter(src map[string]int64) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]int64, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (r *Registry) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var forward map[string]ForwardSample
	if len(r.forward) > 0 {
		forward = make(map[string]ForwardSample, len(r.forward))
		for k, v := range r.forward {
			forward[k] = v
		}
	}
	out := Snapshot{
		Requests:  r.reqs.Load(),
		Errors:    r.errs.Load(),
		Forward:   forward,
		Status429: r.r429.Load(),
		RedisFail: r.redisFail.Load(),
		Instance:  r.Instance,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Rejects:   map[string]int64{},
		Cache: CacheSnapshot{
			Lookup:       copyCounter(r.cacheLookup),
			Hit:          copyCounter(r.cacheHit),
			Miss:         copyCounter(r.cacheMiss),
			Store:        copyCounter(r.cacheStore),
			Coalesce:     copyCounter(r.cacheCoalesce),
			Bypass:       copyCounter(r.cacheBypass),
			Errors:       r.cacheErr.Load(),
			Blocked:      r.cacheBlocked.Load(),
			DeleteErrors: r.cacheDelErr.Load(),
		},
	}
	for k, v := range r.rejects {
		out.Rejects[k] = v
	}
	elapsed := time.Since(r.winStart).Seconds()
	if elapsed < 1 {
		elapsed = 1
	}
	out.WindowSec = int64(elapsed)
	out.QPS = float64(r.winCount) / elapsed
	if out.Requests > 0 {
		out.ErrorRate = float64(out.Errors) / float64(out.Requests)
	}
	out.P99MS = percentile(r.lat, 99)
	return out
}

func percentile(vals []int64, p int) int64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]int64(nil), vals...)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := (len(cp) * p / 100) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func PrometheusText(s Snapshot) string {
	var b strings.Builder
	b.WriteString("# HELP gateway_requests_total Total gateway requests.\n")
	b.WriteString("# TYPE gateway_requests_total counter\n")
	b.WriteString("gateway_requests_total ")
	b.WriteString(strconv.FormatInt(s.Requests, 10))
	b.WriteByte('\n')
	b.WriteString("# HELP gateway_errors_total HTTP status >= 400.\n")
	b.WriteString("# TYPE gateway_errors_total counter\n")
	b.WriteString("gateway_errors_total ")
	b.WriteString(strconv.FormatInt(s.Errors, 10))
	b.WriteByte('\n')
	b.WriteString("# HELP gateway_http_429_total Rate limited responses.\n")
	b.WriteString("# TYPE gateway_http_429_total counter\n")
	b.WriteString("gateway_http_429_total ")
	b.WriteString(strconv.FormatInt(s.Status429, 10))
	b.WriteByte('\n')
	b.WriteString("# HELP gateway_request_p99_milliseconds Rolling P99 latency.\n")
	b.WriteString("# TYPE gateway_request_p99_milliseconds gauge\n")
	b.WriteString("gateway_request_p99_milliseconds ")
	b.WriteString(strconv.FormatInt(s.P99MS, 10))
	b.WriteByte('\n')
	b.WriteString("# HELP gateway_qps Requests in the current minute window.\n")
	b.WriteString("# TYPE gateway_qps gauge\n")
	b.WriteString("gateway_qps ")
	b.WriteString(strconv.FormatFloat(s.QPS, 'f', 3, 64))
	b.WriteByte('\n')
	keys := make([]string, 0, len(s.Rejects))
	for k := range s.Rejects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString("# HELP gateway_gate_rejects_total Rejections by gate name.\n")
	b.WriteString("# TYPE gateway_gate_rejects_total counter\n")
	for _, k := range keys {
		b.WriteString("gateway_gate_rejects_total{gate=\"")
		b.WriteString(k)
		b.WriteString("\"} ")
		b.WriteString(strconv.FormatInt(s.Rejects[k], 10))
		b.WriteByte('\n')
	}
	if len(s.Forward) > 0 {
		names := make([]string, 0, len(s.Forward))
		for name := range s.Forward {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("# HELP gateway_forward_latency_milliseconds_sum Forward latency summed by adapter.\n")
		b.WriteString("# TYPE gateway_forward_latency_milliseconds_sum counter\n")
		b.WriteString("# HELP gateway_forward_latency_milliseconds_count Forwarded requests by adapter.\n")
		b.WriteString("# TYPE gateway_forward_latency_milliseconds_count counter\n")
		for _, name := range names {
			sample := s.Forward[name]
			b.WriteString("gateway_forward_latency_milliseconds_sum{adapter=\"")
			b.WriteString(name)
			b.WriteString("\"} ")
			b.WriteString(strconv.FormatInt(sample.SumMS, 10))
			b.WriteByte('\n')
			b.WriteString("gateway_forward_latency_milliseconds_count{adapter=\"")
			b.WriteString(name)
			b.WriteString("\"} ")
			b.WriteString(strconv.FormatInt(sample.Count, 10))
			b.WriteByte('\n')
		}
	}
	writeCacheCounters(&b, s.Cache)
	return b.String()
}

func writeCacheCounters(b *strings.Builder, c CacheSnapshot) {
	writePathCounter(b, "gateway_response_cache_lookup_total", "Response cache GET attempts.", c.Lookup)
	writePathCounter(b, "gateway_response_cache_hit_total", "Response cache hits that started a replay.", c.Hit)
	writePathCounter(b, "gateway_response_cache_miss_total", "Response cache GET misses.", c.Miss)
	writePathCounter(b, "gateway_response_cache_store_total", "Response cache successful SET.", c.Store)
	writePathCounter(b, "gateway_response_cache_coalesce_total", "Requests that shared an in-process upstream call.", c.Coalesce)
	b.WriteString("# HELP gateway_response_cache_bypass_total Requests that did not read or write the response cache.\n")
	b.WriteString("# TYPE gateway_response_cache_bypass_total counter\n")
	bypassKeys := make([]string, 0, len(c.Bypass))
	for k := range c.Bypass {
		bypassKeys = append(bypassKeys, k)
	}
	sort.Strings(bypassKeys)
	for _, k := range bypassKeys {
		path, reason, _ := strings.Cut(k, "\x00")
		b.WriteString("gateway_response_cache_bypass_total{path=\"")
		b.WriteString(promEscape(path))
		b.WriteString("\",reason=\"")
		b.WriteString(promEscape(reason))
		b.WriteString("\"} ")
		b.WriteString(strconv.FormatInt(c.Bypass[k], 10))
		b.WriteByte('\n')
	}
	writePlainCounter(b, "gateway_response_cache_error_total", "Redis GET or SET failures for the response cache.", c.Errors)
	writePlainCounter(b, "gateway_response_cache_blocked_total", "Cache hits blocked by output safety.", c.Blocked)
	writePlainCounter(b, "gateway_response_cache_delete_error_total", "Failed deletes after an output-safety block.", c.DeleteErrors)
}

func writePathCounter(b *strings.Builder, name, help string, series map[string]int64) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	keys := make([]string, 0, len(series))
	for k := range series {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(name)
		b.WriteString("{path=\"")
		b.WriteString(promEscape(k))
		b.WriteString("\"} ")
		b.WriteString(strconv.FormatInt(series[k], 10))
		b.WriteByte('\n')
	}
}

func writePlainCounter(b *strings.Builder, name, help string, n int64) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(help)
	b.WriteByte('\n')
	b.WriteString("# TYPE ")
	b.WriteString(name)
	b.WriteString(" counter\n")
	b.WriteString(name)
	b.WriteByte(' ')
	b.WriteString(strconv.FormatInt(n, 10))
	b.WriteByte('\n')
}

func promEscape(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", "")
	return strings.ReplaceAll(s, `"`, `\"`)
}
