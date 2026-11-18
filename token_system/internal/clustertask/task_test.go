package clustertask

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

const testToken = "cluster-token-0123456789"

func TestBookClaimExecuteWritebackReplayAndTimeout(t *testing.T) {
	runBookScenarios(t, NewMemory())
}

func runBookScenarios(t *testing.T, book interface {
	Book
	Enroll(ctx context.Context, cluster, token string) error
}) {
	t.Helper()
	ctx := context.Background()
	if err := book.Enroll(ctx, "cluster-a", testToken); err != nil {
		t.Fatal(err)
	}
	if err := book.Enroll(ctx, "cluster-b", "other-token-0123456789"); err != nil {
		t.Fatal(err)
	}
	got, err := book.Authenticate(ctx, testToken)
	if err != nil || got != "cluster-a" {
		t.Fatalf("authenticate: %q %v", got, err)
	}
	if _, err := book.Authenticate(ctx, "nope-nope-nope-nope"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("bad token: %v", err)
	}
	now := time.Date(2026, 11, 17, 8, 0, 0, 0, time.UTC)
	if err := book.Heartbeat(ctx, "cluster-a", now); err != nil {
		t.Fatal(err)
	}

	first, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-1:gpu.deploy", ClusterRef: "cluster-a", Kind: KindGPUDeploy,
		Params: json.RawMessage(`{"model":"m","gpu_count":1}`), Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != StatusPending || first.Attempt != 0 || first.LeaseSec != int(DefaultLease/time.Second) {
		t.Fatalf("enqueued: %+v", first)
	}
	// Same id, same payload, different key order: the stored task, not a second one.
	again, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-1:gpu.deploy", ClusterRef: "cluster-a", Kind: KindGPUDeploy,
		Params: json.RawMessage(`{"gpu_count":1,"model":"m"}`), Now: now,
	})
	if err != nil || again.Status != StatusPending {
		t.Fatalf("idempotent enqueue: %+v %v", again, err)
	}
	if _, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-1:gpu.deploy", ClusterRef: "cluster-a", Kind: KindGPUDeploy,
		Params: json.RawMessage(`{"model":"other"}`), Now: now,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting enqueue: %v", err)
	}

	claimed, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-1", Now: now})
	if err != nil || replay || claimed.TaskID != first.TaskID || claimed.Status != StatusClaimed || claimed.Attempt != 1 {
		t.Fatalf("claim: replay=%v task=%+v err=%v", replay, claimed, err)
	}
	// The same agent polling again gets the same lease, not a second attempt.
	held, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-1", Now: now.Add(time.Second)})
	if err != nil || replay || held.Attempt != 1 || !held.LeaseUntil.Equal(claimed.LeaseUntil) {
		t.Fatalf("repeat claim: replay=%v task=%+v err=%v", replay, held, err)
	}
	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-2", TaskID: claimed.TaskID, Now: now.Add(time.Second)}); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("other owner: %v", err)
	}
	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-b", TaskID: claimed.TaskID, Now: now}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other cluster: %v", err)
	}

	done, replay, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-1", TaskID: claimed.TaskID, Status: StatusSucceeded,
		Outputs: json.RawMessage(`{"endpoint":"http://10.0.0.8","provider":"mock"}`), Now: now.Add(2 * time.Second),
	})
	if err != nil || replay || done.Status != StatusSucceeded || done.Attempt != 1 {
		t.Fatalf("finish: replay=%v task=%+v err=%v", replay, done, err)
	}
	if string(done.Result) != `{"endpoint":"http://10.0.0.8","provider":"mock"}` {
		t.Fatalf("result = %s", done.Result)
	}
	// Repeating the result, even with keys swapped, is the same result.
	replayed, replay, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-1", TaskID: claimed.TaskID, Status: StatusSucceeded,
		Outputs: json.RawMessage(`{"provider":"mock","endpoint":"http://10.0.0.8"}`), Now: now.Add(3 * time.Second),
	})
	if err != nil || !replay || string(replayed.Result) != string(done.Result) {
		t.Fatalf("replay finish: replay=%v result=%s err=%v", replay, replayed.Result, err)
	}
	if _, _, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-1", TaskID: claimed.TaskID, Status: StatusSucceeded,
		Outputs: json.RawMessage(`{"endpoint":"http://other"}`), Now: now.Add(3 * time.Second),
	}); !errors.Is(err, ErrClosed) {
		t.Fatalf("conflicting result: %v", err)
	}
	// Claiming the same id again returns the stored result and does not run it again.
	back, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-2", TaskID: claimed.TaskID, Now: now.Add(4 * time.Second)})
	if err != nil || !replay || back.Status != StatusSucceeded || back.Attempt != 1 || string(back.Result) != string(done.Result) {
		t.Fatalf("replay claim: replay=%v task=%+v err=%v", replay, back, err)
	}
	// Enqueue does not reopen a finished task.
	stuck, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: claimed.TaskID, ClusterRef: "cluster-a", Kind: KindGPUDeploy,
		Params: json.RawMessage(`{"gpu_count":1,"model":"m"}`), Now: now.Add(4 * time.Second),
	})
	if err != nil || stuck.Status != StatusSucceeded {
		t.Fatalf("reopen: %+v %v", stuck, err)
	}

	// Lease expiry puts the task back; the deadline turns it into a permanent timeout.
	leased, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-2:network.attach", ClusterRef: "cluster-a", Kind: KindNetworkAttach,
		Params: json.RawMessage(`{}`), Lease: time.Minute, DeadlineAt: now.Add(10 * time.Minute), Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-1", TaskID: leased.TaskID, Now: now}); err != nil {
		t.Fatal(err)
	}
	// One second before the lease ends the other agent is refused; at the lease
	// instant the task is pending again and can be taken, as a new attempt.
	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-2", TaskID: leased.TaskID, Now: now.Add(time.Minute - time.Second)}); !errors.Is(err, ErrLeaseHeld) {
		t.Fatalf("lease still held: %v", err)
	}
	retaken, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-2", TaskID: leased.TaskID, Now: now.Add(time.Minute)})
	if err != nil || replay || retaken.Attempt != 2 || retaken.LeaseOwner != "agent-2" {
		t.Fatalf("retake: replay=%v task=%+v err=%v", replay, retaken, err)
	}
	if _, _, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-2", TaskID: leased.TaskID, Status: StatusSucceeded,
		Outputs: json.RawMessage(`{"pkey":"0x7fff"}`), Now: now.Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	expiring, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-3:storage.create", ClusterRef: "cluster-a", Kind: KindStorageCreate,
		Params: json.RawMessage(`{"gb":100}`), DeadlineAt: now.Add(time.Minute), Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	timed, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", TaskID: expiring.TaskID, Now: now.Add(time.Minute)})
	if err != nil || !replay || timed.Status != StatusTimedOut || timed.Error != "deadline exceeded" || timed.Attempt != 0 {
		t.Fatalf("timeout: replay=%v task=%+v err=%v", replay, timed, err)
	}
	if _, _, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-1", TaskID: expiring.TaskID, Status: StatusSucceeded,
		Outputs: json.RawMessage(`{}`), Now: now.Add(time.Minute),
	}); !errors.Is(err, ErrClosed) {
		t.Fatalf("finish after timeout: %v", err)
	}
	// A second look still reports the timeout, not a fresh execution.
	timed2, replay, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", TaskID: expiring.TaskID, Now: now.Add(2 * time.Minute)})
	if err != nil || !replay || timed2.Status != StatusTimedOut {
		t.Fatalf("timeout replay: replay=%v task=%+v err=%v", replay, timed2, err)
	}

	failed, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-4:gpu.release", ClusterRef: "cluster-a", Kind: KindGPURelease,
		Params: json.RawMessage(`{}`), Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-1", TaskID: failed.TaskID, Now: now}); err != nil {
		t.Fatal(err)
	}
	bad, replay, err := book.Finish(ctx, FinishRequest{
		Cluster: "cluster-a", Owner: "agent-1", TaskID: failed.TaskID, Status: StatusFailed,
		Error: "  镜像拉取失败  ", Now: now,
	})
	if err != nil || replay || bad.Status != StatusFailed || bad.Error != "镜像拉取失败" {
		t.Fatalf("fail: replay=%v task=%+v err=%v", replay, bad, err)
	}

	if _, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Now: now}); !errors.Is(err, ErrEmpty) {
		t.Fatalf("empty queue: %v", err)
	}
	if _, err := book.Enqueue(ctx, EnqueueRequest{TaskID: "x", ClusterRef: "cluster-a", Kind: "nope", Now: now}); !errors.Is(err, ErrBadTask) {
		t.Fatalf("bad kind: %v", err)
	}
}

func TestConcurrentClaimHandsTheTaskToOneAgent(t *testing.T) {
	book := NewMemory()
	ctx := context.Background()
	if err := book.Enroll(ctx, "cluster-a", testToken); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	if _, err := book.Enqueue(ctx, EnqueueRequest{
		TaskID: "prov-race:gpu.deploy", ClusterRef: "cluster-a", Kind: KindGPUDeploy,
		Params: json.RawMessage(`{}`), Now: now,
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var wins int
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			task, _, err := book.Claim(ctx, ClaimRequest{Cluster: "cluster-a", Owner: "agent-" + itoa(n), Now: now})
			if errors.Is(err, ErrEmpty) {
				return
			}
			if err != nil {
				t.Errorf("claim %d: %v", n, err)
				return
			}
			mu.Lock()
			wins++
			if task.Attempt != 1 || task.TaskID != "prov-race:gpu.deploy" {
				t.Errorf("winner: %+v", task)
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("wins = %d, want 1", wins)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [4]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
