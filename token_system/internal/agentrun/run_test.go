package agentrun

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/gpuwork"
)

func TestRunDeploysOneReplicaAndWritesTheEndpoint(t *testing.T) {
	kube := &recordKube{ready: true}
	kubeSrv := httptest.NewServer(kube)
	defer kubeSrv.Close()
	var mu sync.Mutex
	var claimBody map[string]any
	var resultBody map[string]any
	claimed := false
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/heartbeat"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case strings.HasSuffix(r.URL.Path, "/claim"):
			_ = json.Unmarshal(raw, &claimBody)
			if claimed {
				_, _ = w.Write([]byte(`{"task":null}`))
				return
			}
			claimed = true
			_, _ = w.Write([]byte(`{"task":{"task_id":"p.1","cluster_ref":"cluster-a","kind":"gpu.deploy","status":"claimed","params":{"instance_id":"gpu-0123456789abcdef","tenant_id":3,"sku_code":"gpu-a","order_id":"O-1","model":"llama","gpu_count":1,"gpu_type":"H100"},"deadline_at":"2030-01-01T00:00:00Z"},"replay":false}`))
		case strings.HasSuffix(r.URL.Path, "/result"):
			_ = json.Unmarshal(raw, &resultBody)
			_, _ = w.Write([]byte(`{"task":{"status":"succeeded"},"replay":false}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer platform.Close()

	err := Run(context.Background(), Options{
		BaseURL:  platform.URL,
		Token:    "cluster-token-0123456789",
		Owner:    "agent",
		Once:     true,
		Kube:     &gpuwork.Client{Base: kubeSrv.URL, Poll: 5 * time.Millisecond},
		Template: Config{ClusterRef: "cluster-a", PlatformURL: "http://127.0.0.1:8081"}.Template(),
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	kinds, _ := claimBody["kinds"].([]any)
	if len(kinds) != 2 || kinds[0] != "gpu.deploy" || kinds[1] != "gpu.release" {
		t.Fatalf("claim kinds %#v", claimBody["kinds"])
	}
	if resultBody["status"] != "succeeded" {
		t.Fatalf("result %#v", resultBody)
	}
	out, _ := resultBody["outputs"].(map[string]any)
	if out["endpoint"] != "http://gpu-0123456789abcdef.t-3.svc.cluster.local:8000" || out["provider"] != "vllm" {
		t.Fatalf("outputs %#v", out)
	}
	if !strings.Contains(kube.deployBody, `"replicas":1`) || !strings.Contains(kube.deployBody, `"token-platform/order-id":"O-1"`) {
		t.Fatalf("deployment %s", kube.deployBody)
	}
}

func TestRunDeletesOnRelease(t *testing.T) {
	kube := &recordKube{ready: true, have: true}
	kubeSrv := httptest.NewServer(kube)
	defer kubeSrv.Close()
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/heartbeat") {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/claim") {
			_, _ = w.Write([]byte(`{"task":{"task_id":"r.gpu-0123456789abcdef","kind":"gpu.release","status":"claimed","params":{"instance_id":"gpu-0123456789abcdef","tenant_id":3}},"replay":false}`))
			return
		}
		_, _ = w.Write([]byte(`{"replay":false}`))
	}))
	defer platform.Close()
	if err := Run(context.Background(), Options{
		BaseURL: platform.URL, Token: "cluster-token-0123456789", Once: true,
		Kube: &gpuwork.Client{Base: kubeSrv.URL},
	}); err != nil {
		t.Fatal(err)
	}
	if !kube.deletedDeploy || !kube.deletedService {
		t.Fatalf("deleted deploy=%v service=%v", kube.deletedDeploy, kube.deletedService)
	}
}

type recordKube struct {
	mu             sync.Mutex
	ready          bool
	have           bool
	deployBody     string
	deletedDeploy  bool
	deletedService bool
}

func (f *recordKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/api/v1/namespaces":
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/deployments"):
		raw, _ := io.ReadAll(r.Body)
		f.deployBody = string(raw)
		f.have = true
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/services"):
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet && strings.Contains(path, "/deployments/"):
		if !f.have {
			http.NotFound(w, r)
			return
		}
		ready := 0
		if f.ready {
			ready = 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"readyReplicas": ready}})
	case r.Method == http.MethodGet:
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodDelete && strings.Contains(path, "/deployments/"):
		f.deletedDeploy = true
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodDelete && strings.Contains(path, "/services/"):
		f.deletedService = true
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}
