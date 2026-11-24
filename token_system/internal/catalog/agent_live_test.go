//go:build live

package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"token_system/internal/clustertask"
	"token_system/internal/compute"
	"token_system/internal/store"
	"token_system/internal/testdb"

	"github.com/shopspring/decimal"
)

// The mock agent claims from the same queue the saga writes and finishes
// with the same result shape as cmd/agentmock. It does not talk to Kubernetes.

type boomAlloc struct{}

func (boomAlloc) Allocate(context.Context, string, compute.Hints) (string, json.RawMessage, error) {
	return "", nil, errors.New("local allocator must stay unused")
}
func (boomAlloc) Release(context.Context, string) error {
	return errors.New("local release must stay unused")
}

type boomStorage struct{}

func (boomStorage) Provision(context.Context, int64, SKU, Spec) (string, json.RawMessage, error) {
	return "", nil, errors.New("observed storage must stay unused")
}
func (boomStorage) Release(context.Context, string) error {
	return errors.New("observed storage release must stay unused")
}

type boomNetwork struct{}

func (boomNetwork) Provision(context.Context, int64, SKU, Spec) (string, json.RawMessage, error) {
	return "", nil, errors.New("observed network must stay unused")
}
func (boomNetwork) Release(context.Context, string) error {
	return errors.New("observed network release must stay unused")
}

func TestLiveAgentProvisionMarksRunningOnlyAfterWriteback(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-OK", TenantID: 1,
		Items: []PlanItem{{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)}},
	}); err != nil {
		t.Fatal(err)
	}
	early, err := svc.Store.GetJobByOrder(context.Background(), "O-AGENT-OK")
	if err != nil {
		t.Fatal(err)
	}
	if early.Status != JobProvisioning {
		t.Fatalf("caller returned with job %s; the request must not wait for the agent", early.Status)
	}
	var mu sync.Mutex
	runningBefore := -1
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", nil, func(task clustertask.Task) {
		if task.Kind != clustertask.KindGPUDeploy {
			return
		}
		var n int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM resource_instance WHERE status = 'RUNNING'`).Scan(&n); err != nil {
			t.Errorf("count running: %v", err)
			return
		}
		mu.Lock()
		runningBefore = n
		mu.Unlock()
	})
	driveUntil(t, svc, "O-AGENT-OK", func(job Job) bool { return job.Status == JobActive })
	mu.Lock()
	before := runningBefore
	mu.Unlock()
	if before != 0 {
		t.Fatalf("running instances before the agent wrote back: %d, want 0", before)
	}
	job, err := svc.Store.GetJobByOrder(context.Background(), "O-AGENT-OK")
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != JobActive {
		t.Fatalf("job %s (%s)", job.Status, job.RollbackReason)
	}
	insts, err := svc.Store.ListInstancesByProvisioning(context.Background(), job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 1 || insts[0].Status != InstRunning {
		t.Fatalf("instances %+v", insts)
	}
	if !strings.Contains(string(insts[0].SpecJSON), `"mock"`) {
		t.Fatalf("spec %s", insts[0].SpecJSON)
	}
	steps, err := svc.Store.ListSteps(context.Background(), job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	var provisioned bool
	for _, st := range steps {
		if st.Kind == StepKindProvision && st.ResourceType == TypeCompute && st.Status == StepSucceeded {
			provisioned = true
		}
	}
	if !provisioned {
		t.Fatalf("steps %+v", steps)
	}
}

func TestLiveAgentProvisionTimeoutCompensates(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	svc.TaskWait = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", map[string]bool{clustertask.KindGPUDeploy: true}, nil)

	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-TIMEOUT", TenantID: 1,
		Items: []PlanItem{
			{SKUCode: "net-a", Quantity: decimal.NewFromInt(1)},
			{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	driveUntil(t, svc, "O-AGENT-TIMEOUT", func(job Job) bool {
		return job.Status == JobRolledBack || job.Status == JobPartial
	})
	job, jerr := svc.Store.GetJobByOrder(context.Background(), "O-AGENT-TIMEOUT")
	if jerr != nil {
		t.Fatal(jerr)
	}
	if job.Status != JobRolledBack {
		t.Fatalf("job %s (%s)", job.Status, job.RollbackReason)
	}
	insts, ierr := svc.Store.ListInstancesByProvisioning(context.Background(), job.ProvisioningID)
	if ierr != nil {
		t.Fatal(ierr)
	}
	for _, inst := range insts {
		if inst.Status == InstRunning {
			t.Fatalf("instance %s is running after timeout", inst.InstanceID)
		}
		if inst.ResourceType == TypeCompute {
			t.Fatalf("gpu instance was stored before the agent replied: %+v", inst)
		}
	}
	if len(insts) != 1 || insts[0].ResourceType != TypeNetwork || insts[0].Status != InstFailed {
		t.Fatalf("instances %+v", insts)
	}
	steps, serr := svc.Store.ListSteps(context.Background(), job.ProvisioningID)
	if serr != nil {
		t.Fatal(serr)
	}
	var netOK, gpuFailed bool
	for _, step := range steps {
		if step.Kind != StepKindProvision {
			continue
		}
		switch step.ResourceType {
		case TypeNetwork:
			netOK = step.Status == StepSucceeded && step.CompensateStatus == StepCompensateOK
		case TypeCompute:
			gpuFailed = step.Status == StepFailed && step.CompensateStatus == StepCompensateOK &&
				strings.Contains(step.ErrorMessage, "集群任务超时")
		}
	}
	if !netOK || !gpuFailed {
		t.Fatalf("steps %+v", steps)
	}
	rows, qerr := st.DB.Query(`SELECT kind, status FROM cluster_task ORDER BY created_at, task_id`)
	if qerr != nil {
		t.Fatal(qerr)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var kind, status string
		if err := rows.Scan(&kind, &status); err != nil {
			t.Fatal(err)
		}
		got[kind] = status
	}
	want := map[string]string{
		clustertask.KindNetworkAttach:  clustertask.StatusSucceeded,
		clustertask.KindGPUDeploy:      clustertask.StatusTimedOut,
		clustertask.KindNetworkRelease: clustertask.StatusSucceeded,
		clustertask.KindGPURelease:     clustertask.StatusSucceeded,
	}
	for kind, status := range want {
		if got[kind] != status {
			t.Fatalf("task %s = %q, want %q (all %v)", kind, got[kind], status, got)
		}
	}
}

func TestLiveAgentLateSuccessBecomesRunning(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	svc.TaskWait = time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", map[string]bool{
		clustertask.KindGPUDeploy:  true,
		clustertask.KindGPURelease: true,
	}, nil)

	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-LATE", TenantID: 1,
		Items: []PlanItem{
			{SKUCode: "net-a", Quantity: decimal.NewFromInt(1)},
			{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var gpuID string
	waitUntil(t, func() bool {
		_ = svc.DriveOnce(context.Background())
		rows, err := st.DB.Query(`SELECT task_id, kind, status FROM cluster_task`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]string{}
		ids := map[string]string{}
		for rows.Next() {
			var id, kind, status string
			if err := rows.Scan(&id, &kind, &status); err != nil {
				t.Fatal(err)
			}
			got[kind] = status
			ids[kind] = id
		}
		if got[clustertask.KindGPUDeploy] == clustertask.StatusTimedOut && got[clustertask.KindGPURelease] == clustertask.StatusPending {
			gpuID = ids[clustertask.KindGPUDeploy]
			return true
		}
		return false
	})
	if _, _, err := book.Finish(context.Background(), clustertask.FinishRequest{
		Cluster: "cluster-a", Owner: "mock", TaskID: gpuID, Status: clustertask.StatusSucceeded,
		Outputs: json.RawMessage(`{"provider":"mock"}`),
	}); err != nil {
		t.Fatal(err)
	}
	driveUntil(t, svc, "O-AGENT-LATE", func(job Job) bool { return job.Status == JobActive })
	insts, err := svc.Store.ListInstancesByProvisioning(context.Background(), mustJob(t, svc, "O-AGENT-LATE").ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	if len(insts) != 2 {
		t.Fatalf("instances %+v", insts)
	}
	for _, inst := range insts {
		if inst.Status != InstRunning {
			t.Fatalf("instance %+v", inst)
		}
	}
	var release string
	if err := st.DB.QueryRow(`SELECT status FROM cluster_task WHERE kind = ?`, clustertask.KindGPURelease).Scan(&release); err != nil {
		t.Fatal(err)
	}
	if release != clustertask.StatusCancelled {
		t.Fatalf("gpu release %s", release)
	}
	var networkReleases int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM cluster_task WHERE kind = ?`, clustertask.KindNetworkRelease).Scan(&networkReleases); err != nil {
		t.Fatal(err)
	}
	if networkReleases != 0 {
		t.Fatalf("network was released after the late success: %d", networkReleases)
	}
}

func TestLiveAgentResumesAfterTheCallerReturns(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-RESUME", TenantID: 1,
		Items: []PlanItem{{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)}},
	}); err != nil {
		t.Fatal(err)
	}
	job := mustJob(t, svc, "O-AGENT-RESUME")
	if job.Status != JobProvisioning {
		t.Fatalf("job %s", job.Status)
	}
	steps, err := svc.Store.ListSteps(context.Background(), job.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	var check, cluster, provision bool
	for _, step := range steps {
		switch step.Kind {
		case StepKindCheck:
			check = step.Status == StepSucceeded
		case StepKindCluster:
			cluster = step.Status == StepSucceeded
		case StepKindProvision:
			provision = step.Status == StepRunning
		}
	}
	if !check || !cluster || !provision {
		t.Fatalf("steps %+v", steps)
	}
	resumed := NewService(NewStore(st.DB))
	resumed.Tasks = book
	resumed.TaskWait = 10 * time.Second
	resumed.Compute = boomAlloc{}
	resumed.Storage = boomStorage{}
	resumed.Network = boomNetwork{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", nil, nil)
	driveUntil(t, resumed, "O-AGENT-RESUME", func(job Job) bool { return job.Status == JobActive })
	done := mustJob(t, resumed, "O-AGENT-RESUME")
	again, err := resumed.Store.ListSteps(context.Background(), done.ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	var bind, settle bool
	for _, step := range again {
		if step.Kind == StepKindBind && step.Status == StepSucceeded {
			bind = true
		}
		if step.Kind == StepKindSettle && step.Status == StepSucceeded {
			settle = true
		}
	}
	if !bind || !settle {
		t.Fatalf("steps %+v", again)
	}
}

func TestLiveAgentReleaseReturnsBeforeTheWriteback(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	ctx, cancel := context.WithCancel(context.Background())
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", nil, nil)
	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-REL", TenantID: 1,
		Items: []PlanItem{{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)}},
	}); err != nil {
		t.Fatal(err)
	}
	driveUntil(t, svc, "O-AGENT-REL", func(job Job) bool { return job.Status == JobActive })
	cancel()
	job := mustJob(t, svc, "O-AGENT-REL")
	insts, err := svc.Store.ListInstancesByProvisioning(context.Background(), job.ProvisioningID)
	if err != nil || len(insts) != 1 || insts[0].Status != InstRunning {
		t.Fatalf("instances %+v %v", insts, err)
	}
	svc.TaskWait = time.Second
	// The agent is not running. Waiting would sit until the deadline and then
	// fail. Returning while the instance is still running shows the request
	// only queued the delete.
	got, err := svc.ReleaseInstance(context.Background(), insts[0].InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != InstRunning {
		t.Fatalf("release returned %s; the request must not wait for the agent", got.Status)
	}
	var status string
	if err := st.DB.QueryRow(`SELECT status FROM cluster_task WHERE task_id = ?`, clustertask.ReleaseTaskID(insts[0].InstanceID)).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != clustertask.StatusPending && status != clustertask.StatusClaimed {
		t.Fatalf("release task %s", status)
	}
	waitUntil(t, func() bool {
		task, err := book.Get(context.Background(), clustertask.ReleaseTaskID(insts[0].InstanceID))
		return err == nil && task.Status == clustertask.StatusTimedOut
	})
	again, err := svc.ReleaseInstance(context.Background(), insts[0].InstanceID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Status != InstRunning {
		t.Fatalf("second click returned %s", again.Status)
	}
	if err := st.DB.QueryRow(`SELECT status FROM cluster_task WHERE task_id = ?`, clustertask.ReleaseTaskID(insts[0].InstanceID)).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != clustertask.StatusPending && status != clustertask.StatusClaimed {
		t.Fatalf("release was not reopened: %s", status)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", nil, nil)
	waitUntil(t, func() bool {
		_ = svc.DriveOnce(context.Background())
		cur, err := svc.Store.GetInstance(context.Background(), insts[0].InstanceID)
		return err == nil && cur.Status == InstReleased
	})
}

func TestLiveAgentClaimedLateSuccessStaysOffUntilTheClaimEnds(t *testing.T) {
	st, svc, book := openAgentSaga(t)
	svc.TaskWait = time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go serveAgentTasks(ctx, st.DB, book, "cluster-a", map[string]bool{
		clustertask.KindGPUDeploy:  true,
		clustertask.KindGPURelease: true,
	}, nil)
	if err := svc.RunProvisioning(context.Background(), PaidOrder{
		OrderNo: "O-AGENT-HELD", TenantID: 1,
		Items: []PlanItem{
			{SKUCode: "net-a", Quantity: decimal.NewFromInt(1)},
			{SKUCode: "gpu-a", Quantity: decimal.NewFromInt(1)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var gpuTask, releaseTask string
	waitUntil(t, func() bool {
		_ = svc.DriveOnce(context.Background())
		rows, err := st.DB.Query(`SELECT task_id, kind, status FROM cluster_task`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		got := map[string]string{}
		ids := map[string]string{}
		for rows.Next() {
			var id, kind, status string
			if err := rows.Scan(&id, &kind, &status); err != nil {
				t.Fatal(err)
			}
			got[kind] = status
			ids[kind] = id
		}
		if got[clustertask.KindGPUDeploy] == clustertask.StatusTimedOut && got[clustertask.KindGPURelease] == clustertask.StatusPending {
			gpuTask = ids[clustertask.KindGPUDeploy]
			releaseTask = ids[clustertask.KindGPURelease]
			return true
		}
		return false
	})
	if _, err := st.DB.Exec(`
		UPDATE cluster_task
		SET deadline_at = DATE_ADD(NOW(3), INTERVAL 5 MINUTE), lease_sec = 30,
		    status = 'pending', lease_owner = '', lease_until = NULL
		WHERE task_id = ?`, releaseTask); err != nil {
		t.Fatal(err)
	}
	if _, _, err := book.Claim(context.Background(), clustertask.ClaimRequest{
		Cluster: "cluster-a", Owner: "holder", TaskID: releaseTask,
	}); err != nil {
		t.Fatal(err)
	}
	parked, _, err := book.Finish(context.Background(), clustertask.FinishRequest{
		Cluster: "cluster-a", Owner: "mock", TaskID: gpuTask, Status: clustertask.StatusSucceeded,
		Outputs: json.RawMessage(`{"provider":"mock"}`),
	})
	if err != nil || parked.Status != clustertask.StatusTimedOut || parked.Error != clustertask.LateSuccessParked {
		t.Fatalf("park %+v %v", parked, err)
	}
	for i := 0; i < 5; i++ {
		if err := svc.DriveOnce(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	job := mustJob(t, svc, "O-AGENT-HELD")
	if job.Status == JobActive {
		t.Fatal("job became active while the release was still claimed")
	}
	var running int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM resource_instance WHERE status = 'RUNNING'`).Scan(&running); err != nil {
		t.Fatal(err)
	}
	if running != 0 {
		t.Fatalf("running instances while the release is claimed: %d", running)
	}
	if _, err := st.DB.Exec(`
		UPDATE cluster_task
		SET lease_until = DATE_SUB(NOW(3), INTERVAL 1 SECOND)
		WHERE task_id = ?`, releaseTask); err != nil {
		t.Fatal(err)
	}
	driveUntil(t, svc, "O-AGENT-HELD", func(job Job) bool { return job.Status == JobActive })
	insts, err := svc.Store.ListInstancesByProvisioning(context.Background(), mustJob(t, svc, "O-AGENT-HELD").ProvisioningID)
	if err != nil {
		t.Fatal(err)
	}
	for _, inst := range insts {
		if inst.Status != InstRunning {
			t.Fatalf("instance %+v", inst)
		}
	}
	var releaseStatus string
	if err := st.DB.QueryRow(`SELECT status FROM cluster_task WHERE task_id = ?`, releaseTask).Scan(&releaseStatus); err != nil {
		t.Fatal(err)
	}
	if releaseStatus != clustertask.StatusCancelled {
		t.Fatalf("release %s", releaseStatus)
	}
	if _, _, err := book.Finish(context.Background(), clustertask.FinishRequest{
		Cluster: "cluster-a", Owner: "holder", TaskID: releaseTask, Status: clustertask.StatusSucceeded,
		Outputs: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool {
		_ = svc.DriveOnce(context.Background())
		var n int
		err := st.DB.QueryRow(`SELECT COUNT(*) FROM resource_instance WHERE provisioning_id = ? AND resource_type = ? AND status = 'RUNNING'`,
			job.ProvisioningID, TypeCompute).Scan(&n)
		return err == nil && n == 0
	})
	var gpuStatus string
	if err := st.DB.QueryRow(`
		SELECT status FROM resource_instance
		WHERE provisioning_id = ? AND resource_type = ?`, job.ProvisioningID, TypeCompute).Scan(&gpuStatus); err != nil {
		t.Fatal(err)
	}
	if gpuStatus == InstRunning || gpuStatus == InstCreating {
		t.Fatalf("gpu stayed %s after the agent reported the delete", gpuStatus)
	}
}

func mustJob(t *testing.T, svc *Service, orderNo string) Job {
	t.Helper()
	job, err := svc.Store.GetJobByOrder(context.Background(), orderNo)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func waitUntil(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition was not met")
}

func driveUntil(t *testing.T, svc *Service, orderNo string, done func(Job) bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var last Job
	for time.Now().Before(deadline) {
		_ = svc.DriveOnce(context.Background())
		job, err := svc.Store.GetJobByOrder(context.Background(), orderNo)
		if err != nil {
			t.Fatal(err)
		}
		last = job
		if done(job) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	steps, _ := svc.Store.ListSteps(context.Background(), last.ProvisioningID)
	t.Fatalf("job stayed %s (%s) steps=%+v", last.Status, last.RollbackReason, steps)
}

func openAgentSaga(t *testing.T) (*store.Store, *Service, *clustertask.SQLBook) {
	t.Helper()
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	svc := NewService(NewStore(st.DB))
	book := clustertask.NewSQL(st.DB)
	svc.Tasks = book
	svc.TaskWait = 10 * time.Second
	svc.Compute = boomAlloc{}
	svc.Storage = boomStorage{}
	svc.Network = boomNetwork{}
	mk := func(code, name, typ, spec string) {
		t.Helper()
		if _, err := svc.CreateSKU(context.Background(), SKUWrite{
			SKUCode: code, Name: name, ResourceType: typ, BillingMode: BillSubscription, Status: StatusOffSale, Spec: []byte(spec),
		}); err != nil {
			t.Fatal(err)
		}
	}
	mk("net-a", "网络", TypeNetwork, `{"bandwidth_mbps":100,"cluster_ref":"cluster-a"}`)
	mk("gpu-a", "GPU", TypeCompute, `{"gpu_type":"H100","gpu_count":1,"model":"m","cluster_ref":"cluster-a"}`)
	return st, svc, book
}

func serveAgentTasks(ctx context.Context, db *sql.DB, book *clustertask.SQLBook, cluster string, skip map[string]bool, before func(clustertask.Task)) {
	const owner = "mock"
	for ctx.Err() == nil {
		rows, err := db.QueryContext(ctx, `
			SELECT task_id, kind FROM cluster_task
			WHERE cluster_ref = ? AND status = 'pending'
			ORDER BY created_at, task_id`, cluster)
		if err != nil {
			return
		}
		var pick string
		for rows.Next() {
			var id, kind string
			if err := rows.Scan(&id, &kind); err != nil {
				rows.Close()
				return
			}
			if skip[kind] {
				continue
			}
			pick = id
			break
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return
		}
		if pick == "" {
			timer := time.NewTimer(15 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			continue
		}
		task, _, err := book.Claim(ctx, clustertask.ClaimRequest{Cluster: cluster, Owner: owner, TaskID: pick})
		if err != nil {
			continue
		}
		if before != nil {
			before(task)
		}
		out, _ := json.Marshal(map[string]any{"provider": "mock", "kind": task.Kind, "task_id": task.TaskID})
		_, _, _ = book.Finish(ctx, clustertask.FinishRequest{
			Cluster: cluster, Owner: owner, TaskID: task.TaskID,
			Status: clustertask.StatusSucceeded, Outputs: out,
		})
	}
}
