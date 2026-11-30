package observe

import (
	"strings"
	"testing"
)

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
