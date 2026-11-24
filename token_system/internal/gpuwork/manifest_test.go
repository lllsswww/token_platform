package gpuwork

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
)

func TestBuildPinsOneReplicaAndTheFourLabels(t *testing.T) {
	w, err := Build(Request{
		InstanceID: "gpu-0123456789abcdef",
		TenantID:   3,
		SKU:        "gpu-a",
		OrderID:    "O-1",
		Model:      "llama",
		GPUCount:   2,
		GPUType:    "H100",
		APIKey:     "secret-key",
		Image:      "harbor.example/vllm/vllm-openai:v0.32.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.Namespace != "t-3" || w.Result.Endpoint != "http://gpu-0123456789abcdef.t-3.svc.cluster.local:8000" {
		t.Fatalf("ns %s endpoint %s", w.Namespace, w.Result.Endpoint)
	}
	if w.Result.EngineVersion != "v0.32.0" || w.Result.APIKey != "secret-key" || w.Result.Provider != "vllm" {
		t.Fatalf("result %+v", w.Result)
	}
	spec := w.Deployment["spec"].(map[string]any)
	if spec["replicas"] != 1 {
		t.Fatalf("replicas %#v", spec["replicas"])
	}
	tmpl := spec["template"].(map[string]any)
	labels := tmpl["metadata"].(map[string]any)["labels"].(map[string]string)
	for _, key := range []string{LabelTenant, LabelInstance, LabelOrder, LabelSKU} {
		if labels[key] == "" {
			t.Fatalf("missing label %s in %#v", key, labels)
		}
	}
	if labels[LabelTenant] != "3" || labels[LabelInstance] != "gpu-0123456789abcdef" || labels[LabelOrder] != "O-1" || labels[LabelSKU] != "gpu-a" {
		t.Fatalf("labels %#v", labels)
	}
	pod := tmpl["spec"].(map[string]any)
	containers := pod["containers"].([]any)
	c := containers[0].(map[string]any)
	args := strings.Join(c["args"].([]string), " ")
	if !strings.Contains(args, "--tensor-parallel-size 2") || !strings.Contains(args, "--model /models/llama") || !strings.Contains(args, "--served-model-name llama") {
		t.Fatalf("args %s", args)
	}
	if strings.Contains(args, "volume") {
		t.Fatal("storage volume belongs to a later batch")
	}
	limits := c["resources"].(map[string]any)["limits"].(map[string]any)
	if limits["nvidia.com/gpu"] != "2" {
		t.Fatalf("gpu %#v", limits["nvidia.com/gpu"])
	}
	svc := w.Service["spec"].(map[string]any)
	if svc["type"] != "ClusterIP" {
		t.Fatalf("service %#v", svc["type"])
	}
}

func TestDeployWritesEndpointAndDoesNotCreateASecondReplica(t *testing.T) {
	api := newFakeKube(true)
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := &Client{Base: srv.URL, Poll: 5 * time.Millisecond}
	in := sampleRequest()
	got, err := c.Deploy(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.Endpoint != "http://gpu-0123456789abcdef.t-3.svc.cluster.local:8000" || got.APIKey == "" {
		t.Fatalf("%+v", got)
	}
	posts := api.snapshot()
	if _, err := c.Deploy(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	again := api.snapshot()
	if again.deployPosts != posts.deployPosts || again.servicePosts != posts.servicePosts {
		t.Fatalf("second deploy created another object: before %+v after %+v", posts, again)
	}
	if len(again.deletes) != 0 {
		t.Fatalf("ready replica was deleted: %v", again.deletes)
	}
}

func TestDeployTimeoutDeletesTheHalfFinishedWorkload(t *testing.T) {
	api := newFakeKube(false)
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := &Client{Base: srv.URL, Poll: 5 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	_, err := c.Deploy(ctx, sampleRequest())
	if err == nil || !strings.Contains(err.Error(), "已删除半成品工作负载") {
		t.Fatalf("err %v", err)
	}
	got := api.snapshot()
	if !got.deleted("deployments") || !got.deleted("services") {
		t.Fatalf("deletes %v", got.deletes)
	}
}

func sampleRequest() Request {
	return Request{
		InstanceID: "gpu-0123456789abcdef",
		TenantID:   3,
		SKU:        "gpu-a",
		OrderID:    "O-1",
		Model:      "llama",
		GPUCount:   1,
		GPUType:    "H100",
		APIKey:     "k",
	}
}

type fakeKube struct {
	mu           sync.Mutex
	ready        bool
	deployPosts  int
	servicePosts int
	deletes      []string
	haveDeploy   bool
	haveService  bool
}

func newFakeKube(ready bool) *fakeKube {
	return &fakeKube{ready: ready}
}

type fakeSnap struct {
	deployPosts  int
	servicePosts int
	deletes      []string
}

func (s fakeSnap) deleted(part string) bool {
	for _, d := range s.deletes {
		if strings.Contains(d, part) {
			return true
		}
	}
	return false
}

func (f *fakeKube) snapshot() fakeSnap {
	f.mu.Lock()
	defer f.mu.Unlock()
	return fakeSnap{deployPosts: f.deployPosts, servicePosts: f.servicePosts, deletes: append([]string(nil), f.deletes...)}
}

func (f *fakeKube) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/api/v1/namespaces":
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/deployments"):
		f.deployPosts++
		f.haveDeploy = true
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/services"):
		f.servicePosts++
		f.haveService = true
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusCreated)
	case r.Method == http.MethodGet && strings.Contains(path, "/deployments/"):
		if !f.haveDeploy {
			http.NotFound(w, r)
			return
		}
		ready := 0
		if f.ready {
			ready = 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": map[string]any{"readyReplicas": ready}})
	case r.Method == http.MethodGet && strings.Contains(path, "/services/"):
		if !f.haveService {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodDelete:
		f.deletes = append(f.deletes, path)
		if strings.Contains(path, "/deployments/") {
			f.haveDeploy = false
		}
		if strings.Contains(path, "/services/") {
			f.haveService = false
		}
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}
