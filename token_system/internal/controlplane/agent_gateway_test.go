package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"token_system/internal/agentmock"
	"token_system/internal/clustertask"
)

const agentToken = "cluster-token-0123456789"

func TestAgentGatewayNilIs503(t *testing.T) {
	r := (&Server{}).Engine()
	w := do(r, http.MethodPost, "/agent/v1/heartbeat", `{}`, withHeader("Authorization", "Bearer "+agentToken))
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "CLUSTER_AGENT_NOT_CONFIGURED") {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if strings.Contains(strings.ToLower(w.Body.String()), "sql:") {
		t.Fatalf("leaked: %s", w.Body.String())
	}
}

func TestAgentGatewayClaimWritebackReplayTimeout(t *testing.T) {
	book := clustertask.NewMemory()
	ctx := context.Background()
	if err := book.Enroll(ctx, "cluster-a", agentToken); err != nil {
		t.Fatal(err)
	}
	if err := book.Enroll(ctx, "cluster-b", "other-token-0123456789"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	s := &Server{Agents: book, clock: func() time.Time { return now }}
	r := s.Engine()
	auth := withHeader("Authorization", "Bearer "+agentToken)

	w := do(r, http.MethodPost, "/agent/v1/tasks/claim", `{}`)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "AGENT_UNAUTHORIZED") {
		t.Fatalf("missing token: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{}`, withHeader("Authorization", "Bearer nope-nope-nope-nope"))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("bad token: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/heartbeat", `{}`, auth, withHeader("Origin", "https://evil.example"))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "CSRF_ORIGIN_DENIED") {
		t.Fatalf("csrf: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"cluster_ref":"cluster-a"`) {
		t.Fatalf("heartbeat: %s", w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"wait_sec":21}`, auth)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "INVALID_TASK") {
		t.Fatalf("wait: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"extra":1}`, auth)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{}`, auth)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"task":null`) {
		t.Fatalf("empty: %d %s", w.Code, w.Body.String())
	}

	if _, err := book.Enqueue(ctx, clustertask.EnqueueRequest{
		TaskID: "job-1:gpu.deploy", ClusterRef: "cluster-a", Kind: clustertask.KindGPUDeploy,
		Params: json.RawMessage(`{"gpus":1}`), Now: now, DeadlineAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"owner":"agent-a"}`, auth)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"claimed"`) {
		t.Fatalf("claim: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/job-1%3Agpu.deploy/result",
		`{"status":"succeeded","owner":"agent-b","outputs":{"ok":true}}`,
		withHeader("Authorization", "Bearer other-token-0123456789"))
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "TASK_NOT_FOUND") {
		t.Fatalf("other cluster: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/job-1%3Agpu.deploy/result",
		`{"status":"succeeded","owner":"agent-b","outputs":{"ok":true}}`, auth)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "TASK_NOT_CLAIMED") {
		t.Fatalf("other owner finish: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"task_id":"job-1:gpu.deploy","owner":"agent-b"}`, auth)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "TASK_LEASE_HELD") {
		t.Fatalf("lease: %d %s", w.Code, w.Body.String())
	}
	body := `{"status":"succeeded","owner":"agent-a","outputs":{"provider":"mock","kind":"gpu.deploy"}}`
	w = do(r, http.MethodPost, "/agent/v1/tasks/job-1%3Agpu.deploy/result", body, auth)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"replay":true`) {
		t.Fatalf("finish: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/job-1%3Agpu.deploy/result", body, auth)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"replay":true`) {
		t.Fatalf("replay: %d %s", w.Code, w.Body.String())
	}
	w = do(r, http.MethodPost, "/agent/v1/tasks/job-1%3Agpu.deploy/result",
		`{"status":"failed","owner":"agent-a","error":"no"}`, auth)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "TASK_CLOSED") {
		t.Fatalf("closed: %d %s", w.Code, w.Body.String())
	}

	if _, err := book.Enqueue(ctx, clustertask.EnqueueRequest{
		TaskID: "job-2:gpu.release", ClusterRef: "cluster-a", Kind: clustertask.KindGPURelease,
		Now: now, DeadlineAt: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	w = do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"task_id":"job-2:gpu.release","owner":"agent-a"}`, auth)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"timed_out"`) || !strings.Contains(w.Body.String(), `"replay":true`) {
		t.Fatalf("timeout: %d %s", w.Code, w.Body.String())
	}
}

func TestAgentMockOnceWritesTheResult(t *testing.T) {
	book := clustertask.NewMemory()
	ctx := context.Background()
	if err := book.Enroll(ctx, "cluster-a", agentToken); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	if _, err := book.Enqueue(ctx, clustertask.EnqueueRequest{
		TaskID: "prov-9:storage.create", ClusterRef: "cluster-a", Kind: clustertask.KindStorageCreate,
		Params: json.RawMessage(`{"gb":100}`), Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	s := &Server{Agents: book, clock: func() time.Time { return now }}
	srv := httptest.NewServer(s.Engine())
	defer srv.Close()
	if err := agentmock.Run(ctx, agentmock.Options{
		BaseURL: srv.URL, Token: agentToken, Owner: "agentmock", Once: true,
	}); err != nil {
		t.Fatal(err)
	}
	task, replay, err := book.Claim(ctx, clustertask.ClaimRequest{
		Cluster: "cluster-a", Owner: "agentmock", TaskID: "prov-9:storage.create", Now: now,
	})
	if err != nil || !replay || task.Status != clustertask.StatusSucceeded {
		t.Fatalf("%+v replay=%v err=%v", task, replay, err)
	}
	if !strings.Contains(string(task.Result), `"provider":"mock"`) || !strings.Contains(string(task.Result), `"task_id":"prov-9:storage.create"`) {
		t.Fatalf("result %s", task.Result)
	}
	if err := agentmock.Run(ctx, agentmock.Options{
		BaseURL: srv.URL, Token: agentToken, Owner: "agentmock", Once: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAgentClaimKindsSkipsStorage(t *testing.T) {
	book := clustertask.NewMemory()
	ctx := context.Background()
	if err := book.Enroll(ctx, "cluster-a", agentToken); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, kind := range []string{clustertask.KindStorageCreate, clustertask.KindGPUDeploy} {
		if _, err := book.Enqueue(ctx, clustertask.EnqueueRequest{
			TaskID: kind, ClusterRef: "cluster-a", Kind: kind,
			Params: json.RawMessage(`{}`), Now: now, DeadlineAt: now.Add(24 * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Millisecond)
	}
	s := &Server{Agents: book, clock: func() time.Time { return now }}
	r := s.Engine()
	w := do(r, http.MethodPost, "/agent/v1/tasks/claim", `{"owner":"agent","kinds":["gpu.deploy","gpu.release"]}`, withHeader("Authorization", "Bearer "+agentToken))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"kind":"gpu.deploy"`) {
		t.Fatalf("claim: %d %s", w.Code, w.Body.String())
	}
	left, err := book.Get(ctx, clustertask.KindStorageCreate)
	if err != nil || left.Status != clustertask.StatusPending {
		t.Fatalf("storage %+v %v", left, err)
	}
}
