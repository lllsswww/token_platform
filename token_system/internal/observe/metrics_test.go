package observe

import (
	"strings"
	"testing"
	"time"
)

func TestResponseCacheMetricsAndAlertWindow(t *testing.T) {
	r := NewRegistry("gw")
	r.ResponseCacheLookup("/v1/embeddings")
	r.ResponseCacheHit("/v1/embeddings")
	r.ResponseCacheBypass("/v1/chat/completions", "body_too_large")
	r.ResponseCacheError()
	txt := PrometheusText(r.Snapshot())
	if !strings.Contains(txt, `gateway_response_cache_lookup_total{path="/v1/embeddings"} 1`) {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, `gateway_response_cache_bypass_total{path="/v1/chat/completions",reason="body_too_large"} 1`) {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, "gateway_response_cache_error_total 1") {
		t.Fatal(txt)
	}
	var win ResponseCacheWindow
	start := time.Now()
	if win.Observe(start, 0) || win.Observe(start.Add(time.Minute), 9) {
		t.Fatal("below threshold")
	}
	if !win.Observe(start.Add(2*time.Minute), 10) {
		t.Fatal("10 errors in the window must alert")
	}
	if win.Observe(start.Add(8*time.Minute), 10) {
		t.Fatal("errors older than 5 minutes must clear")
	}
}

func TestRegistryP99AndPrometheus(t *testing.T) {
	r := NewRegistry("gw-1")
	for i := 1; i <= 100; i++ {
		r.Observe(200, int64(i), "")
	}
	r.Observe(429, 12, "ratelimit")
	s := r.Snapshot()
	if s.Requests != 101 || s.Status429 != 1 {
		t.Fatalf("snap=%+v", s)
	}
	if s.P99MS < 90 {
		t.Fatalf("p99=%d", s.P99MS)
	}
	txt := PrometheusText(s)
	if !strings.Contains(txt, "gateway_http_429_total 1") {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, `gateway_gate_rejects_total{gate="ratelimit"} 1`) {
		t.Fatal(txt)
	}
	r.ObserveForward("litellm", 40)
	r.ObserveForward("", 10)
	txt = PrometheusText(r.Snapshot())
	if !strings.Contains(txt, `gateway_forward_latency_milliseconds_count{adapter="litellm"} 1`) {
		t.Fatal(txt)
	}
	if !strings.Contains(txt, `gateway_forward_latency_milliseconds_count{adapter="direct"} 1`) {
		t.Fatal(txt)
	}
}
