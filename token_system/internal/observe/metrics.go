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
	return b.String()
}
