package collector

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/inventory"
)

func TestMapModelMatchesPoolGPUType(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"NVIDIA A100-SXM4-80GB", "A100"},
		{"nvidia a100-pcie-40gb", "A100"},
		{"NVIDIA H100 80GB HBM3", "H100"},
		{"NVIDIA A100-SXM4-80GB extra", "A100"},
		{"NVIDIA A10", "A10"},
		{"NVIDIA L40S", "L40S"},
		{"Custom ASIC", "Custom ASIC"},
	}
	for _, tc := range cases {
		got := MapModel(tc.raw, nil)
		if got != tc.want {
			t.Errorf("MapModel(%q)=%q, want %q", tc.raw, got, tc.want)
		}
		if !strings.EqualFold(got, tc.want) {
			t.Errorf("%q would not match pool gpu_type %q", got, tc.want)
		}
	}
	if got := MapModel("NVIDIA A100-SXM4-80GB", map[string]string{"nvidia a100-sxm4-80gb": "A100-80"}); got != "A100-80" {
		t.Fatalf("override lost: %s", got)
	}
	if MemoryGB(81920) != 80 || MemoryGB(81559) != 80 {
		t.Fatalf("memory: 81920→%d 81559→%d", MemoryGB(81920), MemoryGB(81559))
	}
}

func TestRecordedFixturesMapStatuses(t *testing.T) {
	gpus := mapFixture(t)
	want := []GPU{
		{NodeName: "gpu-a", UUID: "GPU-a0", Model: "A100", MemoryGB: 80, Status: inventory.GPUAllocated},
		{NodeName: "gpu-a", UUID: "GPU-a1", Model: "A100", MemoryGB: 80, Status: inventory.GPUAllocated},
		{NodeName: "gpu-a", UUID: "GPU-a2", Model: "A100", MemoryGB: 80, Status: inventory.GPUIdle},
		{NodeName: "gpu-a", UUID: "GPU-a3", Model: "A100", MemoryGB: 80, Status: inventory.GPUIdle},
		{NodeName: "gpu-a", UUID: "GPU-xid", Model: "A100", MemoryGB: 80, Status: inventory.GPUUnhealthy},
		{NodeName: "gpu-b", UUID: "GPU-b0", Model: "H100", MemoryGB: 80, Status: inventory.GPUAllocated},
		{NodeName: "gpu-b", UUID: "GPU-b1", Model: "H100", MemoryGB: 80, Status: inventory.GPUDraining},
		{NodeName: "gpu-c", UUID: "GPU-c0", Model: "A100", MemoryGB: 80, Status: inventory.GPUUnhealthy},
	}
	if len(gpus) != len(want) {
		t.Fatalf("got %d cards, want %d (MIG slice must be dropped): %+v", len(gpus), len(want), gpus)
	}
	for i := range want {
		got := gpus[i]
		if got != want[i] {
			t.Errorf("card %d\n got %+v\nwant %+v", i, got, want[i])
		}
		if got.MIGProfile != "" {
			t.Errorf("%s mig_profile = %q", got.UUID, got.MIGProfile)
		}
	}
}

func TestRecordedFixturesRoundTripTheWire(t *testing.T) {
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer prom-token" {
			http.Error(w, "no token", 401)
			return
		}
		name := map[string]string{
			metricFramebuffer: "dcgm_fb.json",
			metricXID:         "dcgm_xid.json",
			metricUtil:        "dcgm_util.json",
		}[r.URL.Query().Get("query")]
		if name == "" {
			http.Error(w, "unknown query", 400)
			return
		}
		http.ServeFile(w, r, filepath.Join("testdata", name))
	}))
	defer prom.Close()
	var kubeHits int
	kube := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kubeHits++
		if r.Method != http.MethodGet {
			http.Error(w, "method", 405)
			return
		}
		if r.Header.Get("Authorization") != "Bearer kube-token" {
			http.Error(w, "no token", 401)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/nodes"):
			http.ServeFile(w, r, filepath.Join("testdata", "nodes.json"))
		case strings.HasPrefix(r.URL.Path, "/api/v1/pods"):
			http.ServeFile(w, r, filepath.Join("testdata", "pods.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer kube.Close()

	src := &clients{
		prom: &Prom{BaseURL: prom.URL, Token: "prom-token", Client: prom.Client()},
		kube: &Kube{BaseURL: kube.URL, Token: "kube-token", Client: kube.Client()},
	}
	body, round, err := Collect(context.Background(), "cluster-a", nil, src)
	if err != nil || !round.Post() || round.GPUs != 8 || round.Storage != 0 || round.Network != 0 {
		t.Fatalf("collect post=%v round=%+v err=%v", round.Post(), round, err)
	}
	assertWire(t, body, true)
	var report inventory.Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	if report.ClusterRef != "cluster-a" || len(report.GPUs) != 8 || report.Storage != nil || report.Network != nil || !report.ObservedAt.IsZero() {
		t.Fatalf("report %+v storage=%v network=%v", report.ClusterRef, report.Storage, report.Network)
	}
	if report.GPUs[0].Status != inventory.GPUAllocated || report.GPUs[0].Model != "A100" {
		t.Fatalf("first card %+v", report.GPUs[0])
	}

	var posted []byte
	inv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer inv" {
			http.Error(w, "unauthorized", 401)
			return
		}
		posted, _ = io.ReadAll(r.Body)
		w.WriteHeader(200)
	}))
	defer inv.Close()
	if err := (&Pusher{URL: inv.URL, Token: "inv", Client: inv.Client()}).Push(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	if string(posted) != string(body) {
		t.Fatalf("pushed %s", posted)
	}
	if kubeHits < 2 {
		t.Fatalf("kube hits %d", kubeHits)
	}
}

func TestQueryFailureOmitsTheClass(t *testing.T) {
	okSnap := Snapshot{Cards: []Card{{
		UUID: "GPU-1", ModelName: "NVIDIA A100-SXM4-80GB", Hostname: "n1", MemoryMiB: 81920, UtilKnown: true,
	}}}
	okNodes := []Node{{Name: "n1", Ready: true}}
	cases := []struct {
		name string
		src  Sources
	}{
		{"dcgm", fake{snapErr: io.ErrUnexpectedEOF, nodes: okNodes}},
		{"nodes", fake{snap: okSnap, nodeErr: io.ErrUnexpectedEOF}},
		{"pods", fake{snap: okSnap, nodes: okNodes, podErr: io.ErrUnexpectedEOF}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, round, err := Collect(context.Background(), "cluster-a", nil, tc.src)
			if err == nil || round.Post() || round.GPUs != 0 {
				t.Fatalf("post=%v round=%+v err=%v", round.Post(), round, err)
			}
			assertWire(t, body, false)
			var report inventory.Report
			if err := json.Unmarshal(body, &report); err != nil {
				t.Fatal(err)
			}
			if report.GPUs != nil || report.Storage != nil || report.Network != nil {
				t.Fatalf("failure must leave every class nil, gpus=%#v", report.GPUs)
			}
		})
	}
}

func TestEmptyDCGMOmitsTheClass(t *testing.T) {
	body, round, err := Collect(context.Background(), "cluster-a", nil, fake{})
	if err == nil || round.Post() || round.GPUs != 0 {
		t.Fatalf("post=%v round=%+v err=%v", round.Post(), round, err)
	}
	assertWire(t, body, false)
	if strings.Contains(string(body), "[]") || strings.Contains(string(body), `"gpus"`) {
		t.Fatalf("body %s", body)
	}
}

func TestUtilFailureStillUsesPodDemand(t *testing.T) {
	// Utilization is a cross-check. Pods alone still mark cards allocated.
	cards := []Card{
		{UUID: "GPU-1", ModelName: "NVIDIA A10", Hostname: "n1", MemoryMiB: 24576},
		{UUID: "GPU-2", ModelName: "NVIDIA A10", Hostname: "n1", MemoryMiB: 24576},
	}
	nodes := []Node{{Name: "n1", Ready: true}}
	pods := []Pod{{Name: "p", NodeName: "n1", Phase: "Running", GPUs: 1}}
	got, err := MapGPUs(cards, nodes, pods, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != inventory.GPUAllocated || got[1].Status != inventory.GPUIdle || got[0].Model != "A10" {
		t.Fatalf("%+v", got)
	}
}

func TestBusyCardsStayAllocatedBeyondPodDemand(t *testing.T) {
	cards := []Card{
		{UUID: "GPU-1", ModelName: "A100", Hostname: "n1", UtilKnown: true, Util: 10},
		{UUID: "GPU-2", ModelName: "A100", Hostname: "n1", UtilKnown: true, Util: 3},
	}
	got, err := MapGPUs(cards, []Node{{Name: "n1", Ready: true}}, []Pod{{Name: "p", NodeName: "n1", Phase: "Running", GPUs: 1}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != inventory.GPUAllocated || got[1].Status != inventory.GPUAllocated {
		t.Fatalf("%+v", got)
	}
}

func TestNotReadyBeatsCordon(t *testing.T) {
	cards := []Card{{UUID: "GPU-1", ModelName: "A100", Hostname: "n1", MemoryMiB: 1024}}
	got, err := MapGPUs(cards, []Node{{Name: "n1", Ready: false, Unschedulable: true}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != inventory.GPUUnhealthy {
		t.Fatalf("%+v", got)
	}
}

func TestAmbiguousHostnameOmitsTheClass(t *testing.T) {
	cards := []Card{{UUID: "GPU-1", ModelName: "A100", Hostname: "node-a.cluster.local"}}
	nodes := []Node{
		{Name: "node-a", Hostname: "other.cluster.local", Ready: true},
		{Name: "worker", Hostname: "node-a", Ready: true},
	}
	if _, err := MapGPUs(cards, nodes, nil, nil); err == nil {
		t.Fatal("expected ambiguous hostname")
	}
}

func TestPodGPUCount(t *testing.T) {
	wide := []byte(`{"items":[{
      "metadata":{"name":"wide"},
      "spec":{
        "nodeName":"n1",
        "initContainers":[
          {"name":"init","resources":{"requests":{"nvidia.com/gpu":"4"}}},
          {"name":"side","restartPolicy":"Always","resources":{"requests":{"nvidia.com/gpu":"1"}}}
        ],
        "containers":[
          {"name":"a","resources":{"requests":{"nvidia.com/gpu":"1"}}},
          {"name":"b","resources":{"limits":{"nvidia.com/gpu": 1}}}
        ]
      },
      "status":{"phase":"Running"}
    }]}`)
	pods, err := parsePods(wide)
	if err != nil {
		t.Fatal(err)
	}
	if len(pods) != 1 || pods[0].GPUs != 5 {
		t.Fatalf("%+v", pods)
	}
	bad := []byte(`{"items":[{"metadata":{"name":"bad"},"spec":{"nodeName":"n1","containers":[{"name":"a","resources":{"requests":{"nvidia.com/gpu":"1.5"}}}]},"status":{"phase":"Running"}}]}`)
	if _, err := parsePods(bad); err == nil {
		t.Fatal("fractional gpu must fail the pod list")
	}
}

func TestNodeListFollowsContinue(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RawQuery)
		if r.URL.Query().Get("continue") == "" {
			_, _ = w.Write([]byte(`{"metadata":{"continue":"page-2"},"items":[{"metadata":{"name":"n1"},"status":{"conditions":[{"type":"Ready","status":"True"}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"metadata":{},"items":[{"metadata":{"name":"n2"},"spec":{"unschedulable":true},"status":{"conditions":[{"type":"Ready","status":"False"}]}}]}`))
	}))
	defer srv.Close()
	nodes, err := (&Kube{BaseURL: srv.URL, Client: srv.Client()}).Nodes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 2 || !nodes[0].Ready || !nodes[1].Unschedulable || nodes[1].Ready {
		t.Fatalf("%+v", nodes)
	}
	if len(paths) != 2 || !strings.Contains(paths[1], "continue=page-2") {
		t.Fatalf("paths %v", paths)
	}
}

func TestPromQueryFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("query") == metricXID {
			http.Error(w, "boom", 500)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
	}))
	defer srv.Close()
	_, err := (&Prom{BaseURL: srv.URL, Client: srv.Client()}).Snapshot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "xid") {
		t.Fatalf("err %v", err)
	}
}

func TestUtilQueryFailureKeepsTheCards(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("query") {
		case metricUtil:
			http.Error(w, "boom", 500)
		case metricFramebuffer:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"UUID":"GPU-1","modelName":"NVIDIA A100-SXM4-80GB","Hostname":"n1"},"value":[1,"81920"]}]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		}
	}))
	defer srv.Close()
	snap, err := (&Prom{BaseURL: srv.URL, Client: srv.Client()}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Cards) != 1 || snap.Cards[0].UtilKnown || snap.Cards[0].UUID != "GPU-1" {
		t.Fatalf("%+v", snap.Cards)
	}
}

func TestDuplicateUUIDFailsTheSnapshot(t *testing.T) {
	body := []byte(`{"status":"success","data":{"resultType":"vector","result":[
      {"metric":{"UUID":"GPU-1","modelName":"A100","Hostname":"n"},"value":[1,"1024"]},
      {"metric":{"UUID":"GPU-1","modelName":"A100","Hostname":"n"},"value":[1,"1024"]}
    ]}}`)
	if _, err := parseProm(body); err != nil {
		t.Fatal(err)
	}
	samples, err := parseProm(body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mergeDCGM(samples, nil, nil, true); err == nil {
		t.Fatal("expected duplicate uuid")
	}
}

func TestRunSkipsPushWhenCollectFails(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.WriteHeader(200)
	}))
	defer srv.Close()
	cfg := Config{ClusterRef: "c", URL: srv.URL, Interval: 20 * time.Millisecond, PrometheusURL: "http://prom"}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	Run(ctx, cfg, fake{snapErr: io.ErrUnexpectedEOF}, "t", func(string, ...any) {})
	if hits != 0 {
		t.Fatalf("failed rounds must not POST, hits=%d", hits)
	}
}

func TestRunPushesFreshBodies(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		w.WriteHeader(200)
	}))
	defer srv.Close()
	cfg := Config{ClusterRef: "c", URL: srv.URL, Interval: 20 * time.Millisecond, PrometheusURL: "http://prom"}
	src := fake{snap: Snapshot{Cards: []Card{{
		UUID: "GPU-1", ModelName: "NVIDIA H100 80GB HBM3", Hostname: "n1", MemoryMiB: 81559, UtilKnown: true,
	}}}, nodes: []Node{{Name: "n1", Ready: true}}}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	Run(ctx, cfg, src, "", func(string, ...any) {})
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) < 2 {
		t.Fatalf("pushes %d", len(bodies))
	}
	if strings.Contains(bodies[0], "observed_at") || !strings.Contains(bodies[0], `"model":"H100"`) {
		t.Fatalf("body %s", bodies[0])
	}
}

func TestParseExampleConfig(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "configs", "collector.example.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if c.ClusterRef != "cluster-a" || c.Interval != DefaultInterval || c.URL != DefaultURL {
		t.Fatalf("%+v", c)
	}
	if _, err := Parse([]byte("cluster_ref: x\nprometheus_url: http://p\nextra: 1\n")); err == nil {
		t.Fatal("unknown key must fail")
	}
	if _, err := Parse([]byte("cluster_ref: x\nprometheus_url: http://p\ninterval: 2m\n")); err == nil {
		t.Fatal("long interval must fail")
	}
}

func TestKubeconfigToken(t *testing.T) {
	ca := []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
	dir := t.TempDir()
	path := filepath.Join(dir, "kubeconfig")
	yaml := "apiVersion: v1\ncurrent-context: ctx\nclusters:\n- name: local\n  cluster:\n    server: https://10.0.0.8:6443\n    certificate-authority-data: " +
		b64(ca) + "\nusers:\n- name: u\n  user:\n    token: kube-token\ncontexts:\n- name: ctx\n  context:\n    cluster: local\n    user: u\n"
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := loadKube(path)
	if err != nil {
		t.Fatal(err)
	}
	if s.Server != "https://10.0.0.8:6443" || s.Token != "kube-token" || string(s.CA) != string(ca) {
		t.Fatalf("%+v", s)
	}
	execYAML := "apiVersion: v1\ncurrent-context: ctx\nclusters:\n- name: local\n  cluster:\n    server: https://10.0.0.8:6443\nusers:\n- name: u\n  user:\n    exec:\n      command: echo\ncontexts:\n- name: ctx\n  context:\n    cluster: local\n    user: u\n"
	if _, err := parseKubeconfig([]byte(execYAML)); err == nil || !strings.Contains(err.Error(), "token or client certificate") {
		t.Fatalf("err %v", err)
	}
}

func TestOnlyOneCollectorPerCluster(t *testing.T) {
	release, err := AcquireLock("collector-lock-test")
	if err != nil {
		t.Skipf("cannot bind loopback port: %v", err)
	}
	defer release()
	if _, err := AcquireLock("collector-lock-test"); err == nil {
		t.Fatal("second collector took the lock")
	}
}

func TestInClusterRequiresEnv(t *testing.T) {
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
	if _, err := inCluster(); err == nil {
		t.Fatal("expected missing cluster env")
	}
}

type fake struct {
	snap       Snapshot
	snapErr    error
	nodes      []Node
	nodeErr    error
	pods       []Pod
	podErr     error
	storage    []Storage
	storageErr error
	network    []Network
	networkErr error
}

func (f fake) Snapshot(context.Context) (Snapshot, error) {
	if f.snapErr != nil {
		return Snapshot{}, f.snapErr
	}
	return f.snap, nil
}
func (f fake) Nodes(context.Context) ([]Node, error) {
	if f.nodeErr != nil {
		return nil, f.nodeErr
	}
	if f.nodes == nil {
		return []Node{}, nil
	}
	return f.nodes, nil
}
func (f fake) Pods(context.Context) ([]Pod, error) {
	if f.podErr != nil {
		return nil, f.podErr
	}
	if f.pods == nil {
		return []Pod{}, nil
	}
	return f.pods, nil
}
func (f fake) Storage(context.Context) ([]Storage, error) {
	if f.storageErr != nil {
		return nil, f.storageErr
	}
	if f.storage == nil {
		return nil, errNotConfigured
	}
	return f.storage, nil
}
func (f fake) Network(context.Context) ([]Network, error) {
	if f.networkErr != nil {
		return nil, f.networkErr
	}
	if f.network == nil {
		return nil, errNotConfigured
	}
	return f.network, nil
}

func mapFixture(t *testing.T) []GPU {
	t.Helper()
	fb := mustSamples(t, "dcgm_fb.json")
	xid := mustSamples(t, "dcgm_xid.json")
	util := mustSamples(t, "dcgm_util.json")
	snap, err := mergeDCGM(fb, xid, util, true)
	if err != nil {
		t.Fatal(err)
	}
	nodes, err := parseNodes(mustRead(t, "nodes.json"))
	if err != nil {
		t.Fatal(err)
	}
	pods, err := parsePods(mustRead(t, "pods.json"))
	if err != nil {
		t.Fatal(err)
	}
	gpus, err := MapGPUs(snap.Cards, nodes, pods, nil)
	if err != nil {
		t.Fatal(err)
	}
	return gpus
}

func mustSamples(t *testing.T, name string) []sample {
	t.Helper()
	s, err := parseProm(mustRead(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func assertWire(t *testing.T, body []byte, include bool) {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["observed_at"]; ok {
		t.Fatalf("observed_at present: %s", body)
	}
	if _, ok := raw["storage"]; ok {
		t.Fatalf("storage present: %s", body)
	}
	if _, ok := raw["network"]; ok {
		t.Fatalf("network present: %s", body)
	}
	_, has := raw["gpus"]
	if has != include {
		t.Fatalf("gpus present=%v want %v body %s", has, include, body)
	}
	if !include && bytesContainsEmpty(body) {
		t.Fatalf("failure body looks like an empty array: %s", body)
	}
}

func bytesContainsEmpty(body []byte) bool {
	return strings.Contains(string(body), "[]")
}

func b64(raw []byte) string {
	return base64.StdEncoding.EncodeToString(raw)
}
