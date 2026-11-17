//go:build live

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"token_system/internal/compute"
	"token_system/internal/notify"
	"token_system/internal/store"
	"token_system/internal/testdb"
)

// Needs a MySQL server (see job_list_live_test.go for the DSN):
//
//	go test -tags live ./internal/catalog -run LiveForceRelease -v
//
// Batch 2B: the platform's force release of a failed provisioning job.

type recCompute struct{ released []string }

func (r *recCompute) Allocate(context.Context, string, compute.Hints) (string, json.RawMessage, error) {
	return "", nil, errors.New("not used")
}
func (r *recCompute) Release(_ context.Context, id string) error {
	r.released = append(r.released, id)
	return nil
}

// flakyStorage fails Release while fail is set.
type flakyStorage struct {
	FakeStorage
	fail     bool
	released []string
}

func (f *flakyStorage) Release(_ context.Context, id string) error {
	if f.fail {
		return errors.New("backend unreachable: secret-internal-address 10.9.8.7")
	}
	f.released = append(f.released, id)
	return nil
}

type fixInst struct {
	id, typ, status string
	hold            bool
	spec            string
}

type forceEnv struct {
	t     *testing.T
	st    *store.Store
	svc   *Service
	comp  *recCompute
	stor  *flakyStorage
	skuID int64
}

func newForceEnv(t *testing.T) *forceEnv {
	t.Helper()
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	env := &forceEnv{t: t, st: st, comp: &recCompute{}, stor: &flakyStorage{}}
	env.svc = NewService(NewStore(st.DB))
	env.svc.Compute = env.comp
	env.svc.Storage = env.stor
	env.svc.Notices = notify.New(st.DB, nil, "")
	res, err := st.DB.Exec(`INSERT INTO resource_sku (sku_code, name, resource_type, spec_json) VALUES ('stor-fr', 'FR storage', 'storage', '{"stock":10,"capacity_gb":100}')`)
	if err != nil {
		t.Fatal(err)
	}
	env.skuID, _ = res.LastInsertId()
	return env
}

func (e *forceEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.st.DB.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

// job seeds a job and its instances. Quantity 2 of stor-fr is in the plan.
func (e *forceEnv) job(tenant int64, id, status, reason string, insts ...fixInst) {
	e.t.Helper()
	plan := `[{"sku_code":"stor-fr","resource_type":"storage","quantity":"2"}]`
	// notify_event has a foreign key on tenant, and INSERT IGNORE hides its failure
	e.exec(`INSERT IGNORE INTO tenant (id, name) VALUES (?, ?)`, tenant, fmt.Sprintf("fr-tenant-%d", tenant))
	e.exec(`INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, rollback_reason)
		VALUES (?, ?, ?, ?, ?, NULLIF(?, ''))`, id, "order-"+id, tenant, plan, status, reason)
	for _, in := range insts {
		sku := "stor-fr"
		if in.typ == "compute" {
			sku = "gpu-fr"
		}
		spec := any(nil)
		if in.spec != "" {
			spec = in.spec
		}
		e.exec(`INSERT INTO resource_instance (instance_id, provisioning_id, tenant_id, sku_code, resource_type, spec_json, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, in.id, id, tenant, sku, in.typ, spec, in.status)
		if in.hold {
			e.exec(`INSERT INTO inventory_hold (holder, kind, target_id, amount) VALUES (?, 'storage', 1, 5)`, in.id)
		}
	}
}

func (e *forceEnv) count(q string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *forceEnv) status(table, key, id string) string {
	e.t.Helper()
	col := map[string]string{"resource_instance": "instance_id", "provisioning_job": "provisioning_id"}[table]
	var s string
	if err := e.st.DB.QueryRow(`SELECT status FROM `+table+` WHERE `+col+` = ?`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *forceEnv) stock() int {
	e.t.Helper()
	var s int
	if err := e.st.DB.QueryRow(`SELECT JSON_EXTRACT(spec_json, '$.stock') FROM resource_sku WHERE id = ?`, e.skuID).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s
}

func (e *forceEnv) holds(ids ...string) int {
	e.t.Helper()
	n := 0
	for _, id := range ids {
		n += e.count(`SELECT COUNT(*) FROM inventory_hold WHERE holder = ?`, id)
	}
	return n
}

const frReason = "供应商回调丢失，资源长期占用"

func TestLiveForceReleaseFailedJob(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(31, "prov-f1", JobFailed, "storage: backend down",
		fixInst{id: "ri-f1-gpu", typ: "compute", status: InstFailed},
		fixInst{id: "ri-f1-sto", typ: "storage", status: InstCompensate, hold: true})

	plan, err := e.svc.PlanForceRelease(ctx, ForceTargetJob, "prov-f1")
	if err != nil || !plan.Eligible || plan.Totals.ToRelease != 2 || plan.Totals.Holds != 1 || plan.Refund != "none" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	// by instance id the same job is found
	byInst, err := e.svc.PlanForceRelease(ctx, ForceTargetInstance, "ri-f1-sto")
	if err != nil || byInst.ProvisioningID != "prov-f1" {
		t.Fatalf("plan by instance = %+v, %v", byInst, err)
	}
	// planning changes nothing
	if e.status("provisioning_job", "", "prov-f1") != JobFailed || e.holds("ri-f1-sto") != 1 {
		t.Fatal("the impact summary must not change anything")
	}

	res, err := e.svc.ForceRelease(ctx, ForceTargetInstance, "ri-f1-sto", ForceReleaseOpts{Reason: frReason, TicketNo: "T-1001"})
	if err != nil {
		t.Fatal(err)
	}
	if res.NoOp || len(res.Released) != 2 || res.PreviousStatus != JobFailed || !res.Notified {
		t.Fatalf("result = %+v", res)
	}
	for _, id := range []string{"ri-f1-gpu", "ri-f1-sto"} {
		if got := e.status("resource_instance", "", id); got != InstReleased {
			t.Fatalf("%s = %s, want RELEASED", id, got)
		}
	}
	if e.holds("ri-f1-gpu", "ri-f1-sto") != 0 {
		t.Fatal("inventory_hold must be empty after a force release")
	}
	if got := e.status("provisioning_job", "", "prov-f1"); got != JobRolledBack {
		t.Fatalf("job = %s, want ROLLED_BACK", got)
	}
	var why string
	if err := e.st.DB.QueryRow(`SELECT rollback_reason FROM provisioning_job WHERE provisioning_id = 'prov-f1'`).Scan(&why); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"平台强制释放：", frReason, "T-1001", "FAILED", "storage: backend down"} {
		if !strings.Contains(why, want) {
			t.Fatalf("rollback_reason %q lacks %q", why, want)
		}
	}
	if len(e.comp.released) != 1 || e.comp.released[0] != "ri-f1-gpu" || len(e.stor.released) != 1 {
		t.Fatalf("providers released compute=%v storage=%v", e.comp.released, e.stor.released)
	}
	// a FAILED job already gave its stock back: nothing is added by the release
	if e.stock() != 10 {
		t.Fatalf("stock = %d, must stay 10 for a FAILED job", e.stock())
	}
	if n := e.count(`SELECT COUNT(*) FROM notify_event WHERE tenant_id = 31 AND type = ?`, notify.TypeForceReleased); n != 1 {
		t.Fatalf("tenant notices = %d, want 1", n)
	}
	var payload, title string
	if err := e.st.DB.QueryRow(`SELECT payload, IFNULL(title, '') FROM notify_event WHERE tenant_id = 31 AND type = ?`, notify.TypeForceReleased).Scan(&payload, &title); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "prov-f1") || !strings.Contains(payload, frReason) || title == "" {
		t.Fatalf("notice payload %q title %q", payload, title)
	}

	// repeat: no-op, no second notice, no more provider calls
	again, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-f1", ForceReleaseOpts{Reason: frReason})
	if err != nil || !again.NoOp || len(again.Released) != 0 {
		t.Fatalf("repeat = %+v, %v", again, err)
	}
	if n := e.count(`SELECT COUNT(*) FROM notify_event WHERE tenant_id = 31 AND type = ?`, notify.TypeForceReleased); n != 1 {
		t.Fatalf("notices after repeat = %d, want 1", n)
	}
	if len(e.comp.released) != 1 || len(e.stor.released) != 1 {
		t.Fatal("a repeated call must not touch the providers again")
	}

	// the job cannot be retried after the platform released it
	if _, err := e.svc.Retry(ctx, "prov-f1"); !errors.Is(err, ErrForceReleased) {
		t.Fatalf("retry after force release: %v", err)
	}
}

func TestLiveForceReleasePartialRestoresStockOnce(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.exec(`UPDATE resource_sku SET spec_json = '{"stock":8,"capacity_gb":100}' WHERE id = ?`, e.skuID) // 10 minus the 2 the job holds
	e.job(32, "prov-p1", JobPartial, "undo failed",
		fixInst{id: "ri-p1-sto", typ: "storage", status: InstCompensate, hold: true},
		fixInst{id: "ri-p1-gpu", typ: "compute", status: InstReleased})

	res, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-p1", ForceReleaseOpts{Reason: frReason})
	if err != nil || len(res.Released) != 1 || res.PreviousStatus != JobPartial {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if e.stock() != 10 {
		t.Fatalf("stock = %d, want 10 (the plan quantity 2 given back once)", e.stock())
	}
	if _, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-p1", ForceReleaseOpts{Reason: frReason}); err != nil {
		t.Fatal(err)
	}
	if e.stock() != 10 {
		t.Fatalf("stock = %d after repeat, must not be counted twice", e.stock())
	}
	if e.holds("ri-p1-sto") != 0 || e.status("provisioning_job", "", "prov-p1") != JobRolledBack {
		t.Fatal("holds must be empty and the job closed")
	}
}

func TestLiveForceReleaseRolledBackResidue(t *testing.T) {
	e := newForceEnv(t)
	e.job(33, "prov-r1", JobRolledBack, "earlier rollback",
		fixInst{id: "ri-r1-sto", typ: "storage", status: InstFailed, hold: true})
	res, err := e.svc.ForceRelease(context.Background(), ForceTargetJob, "prov-r1", ForceReleaseOpts{Reason: frReason})
	if err != nil || len(res.Released) != 1 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if e.holds("ri-r1-sto") != 0 || e.status("resource_instance", "", "ri-r1-sto") != InstReleased {
		t.Fatal("the residue must be released")
	}
	if e.stock() != 10 {
		t.Fatalf("stock = %d: a rolled-back job gave it back already", e.stock())
	}
}

func TestLiveForceReleaseRefusals(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(34, "prov-a1", JobActive, "", fixInst{id: "ri-a1-gpu", typ: "compute", status: InstRunning})
	e.job(34, "prov-a2", JobProvisioning, "", fixInst{id: "ri-a2-sto", typ: "storage", status: InstCreating, hold: true})

	_, err := e.svc.ForceRelease(ctx, ForceTargetInstance, "ri-a1-gpu", ForceReleaseOpts{Reason: frReason})
	if !errors.Is(err, ErrForceReleaseActive) {
		t.Fatalf("ACTIVE job: %v", err)
	}
	if status, code, _ := MapError(err); status != 409 || code != CodeForceReleaseNotAllowed {
		t.Fatalf("ACTIVE job maps to %d %s", status, code)
	}
	_, err = e.svc.ForceRelease(ctx, ForceTargetJob, "prov-a2", ForceReleaseOpts{Reason: frReason})
	if !errors.Is(err, ErrForceReleaseInProgress) {
		t.Fatalf("PROVISIONING job: %v", err)
	}
	if _, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-a1", ForceReleaseOpts{Reason: "太短"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("short reason: %v", err)
	}
	if _, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-none", ForceReleaseOpts{Reason: frReason}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown job: %v", err)
	}
	if _, err := e.svc.ForceRelease(ctx, ForceTargetInstance, "ri-none", ForceReleaseOpts{Reason: frReason}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown instance: %v", err)
	}
	if e.status("resource_instance", "", "ri-a1-gpu") != InstRunning || len(e.comp.released) != 0 {
		t.Fatal("a refused force release must change nothing")
	}
	if e.holds("ri-a2-sto") != 1 || e.status("provisioning_job", "", "prov-a2") != JobProvisioning {
		t.Fatal("a refused force release must keep the holds and the job status")
	}
	// the impact summary says why
	plan, err := e.svc.PlanForceRelease(ctx, ForceTargetJob, "prov-a1")
	if err != nil || plan.Eligible || plan.BlockedCode != CodeForceReleaseNotAllowed || plan.BlockedReason == "" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
}

func TestLiveForceReleaseProviderFailureThenSuccess(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(35, "prov-x1", JobFailed, "boom",
		fixInst{id: "ri-x1-gpu", typ: "compute", status: InstFailed},
		fixInst{id: "ri-x1-sto", typ: "storage", status: InstCompensate, hold: true})
	e.stor.fail = true

	_, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-x1", ForceReleaseOpts{Reason: frReason})
	if !errors.Is(err, ErrForceReleaseProvider) {
		t.Fatalf("want provider failure, got %v", err)
	}
	if status, code, msg := MapError(err); status != 502 || code != CodeForceReleaseProvider || strings.Contains(msg, "10.9.8.7") {
		t.Fatalf("maps to %d %s %q (the provider text must not leak)", status, code, msg)
	}
	if e.status("provisioning_job", "", "prov-x1") != JobFailed ||
		e.status("resource_instance", "", "ri-x1-sto") != InstCompensate ||
		e.status("resource_instance", "", "ri-x1-gpu") != InstFailed || e.holds("ri-x1-sto") != 1 {
		t.Fatal("a provider failure must leave the job, the instances and the holds as they were")
	}
	if n := e.count(`SELECT COUNT(*) FROM notify_event WHERE tenant_id = 35`); n != 0 {
		t.Fatalf("no notice may be written on failure, got %d", n)
	}

	e.stor.fail = false
	res, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-x1", ForceReleaseOpts{Reason: frReason})
	if err != nil || len(res.Released) != 2 {
		t.Fatalf("second call: %+v, %v", res, err)
	}
	if e.status("provisioning_job", "", "prov-x1") != JobRolledBack || e.holds("ri-x1-sto") != 0 {
		t.Fatal("the second call must finish the release")
	}
}

// A compute instance that tenant A runs (ACTIVE job) is never released by
// force-releasing tenant B's failed job: B's job owns no row for it, and the
// release only walks the instances of the job it was asked about.
func TestLiveForceReleaseDoesNotTouchOtherTenantsInstance(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(41, "prov-s-a", JobActive, "", fixInst{id: "ri-shared-gpu", typ: "compute", status: InstRunning})
	e.job(42, "prov-s-b", JobFailed, "gpu is taken",
		fixInst{id: "ri-s-b-sto", typ: "storage", status: InstFailed, hold: true})

	if _, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-s-b", ForceReleaseOpts{Reason: frReason}); err != nil {
		t.Fatal(err)
	}
	if got := e.status("resource_instance", "", "ri-shared-gpu"); got != InstRunning {
		t.Fatalf("tenant A's instance = %s, must stay RUNNING", got)
	}
	if len(e.comp.released) != 0 {
		t.Fatalf("compute released %v, want none", e.comp.released)
	}
	if got := e.status("provisioning_job", "", "prov-s-a"); got != JobActive {
		t.Fatalf("tenant A's job = %s", got)
	}
	// and the tenant of the instance cannot be crossed by a forged target either
	e.exec(`UPDATE resource_instance SET tenant_id = 41 WHERE instance_id = 'ri-s-b-sto'`)
	e.exec(`UPDATE provisioning_job SET status = 'FAILED' WHERE provisioning_id = 'prov-s-b'`)
	e.exec(`UPDATE resource_instance SET status = 'FAILED', released_at = NULL WHERE instance_id = 'ri-s-b-sto'`)
	if _, err := e.svc.ForceRelease(ctx, ForceTargetJob, "prov-s-b", ForceReleaseOpts{Reason: frReason}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an instance of another tenant inside a job must be refused: %v", err)
	}
}

func TestLiveListInstancesFilters(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(51, "prov-l1", JobFailed, "",
		fixInst{id: "ri-l1-a", typ: "compute", status: InstFailed, spec: `{"cluster_ref":"cl-north"}`},
		fixInst{id: "ri-l1-b", typ: "storage", status: InstCompensate},
		fixInst{id: "ri-l1-c", typ: "storage", status: InstRunning, spec: `{"cluster_ref":"cl-south"}`},
		fixInst{id: "ri_l1_%x", typ: "storage", status: InstReleased})
	s := NewStore(e.st.DB)
	ids := func(f ListFilter) []string {
		t.Helper()
		f.TenantID = 51
		f.PageSize = 50
		items, total, err := s.ListInstances(ctx, f)
		if err != nil || total != len(items) {
			t.Fatalf("%+v: total=%d items=%d err=%v", f, total, len(items), err)
		}
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it.InstanceID)
		}
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
		seen := map[string]bool{}
		for _, g := range got {
			seen[g] = true
		}
		for _, w := range want {
			if !seen[w] {
				t.Fatalf("%s = %v, want %v", name, got, want)
			}
		}
	}
	eq("sku", ids(ListFilter{SKUCode: "gpu-fr"}), "ri-l1-a")
	eq("cluster", ids(ListFilter{Cluster: "cl-south"}), "ri-l1-c")
	eq("cluster+sku", ids(ListFilter{Cluster: "cl-south", SKUCode: "gpu-fr"}))
	eq("abnormal", ids(ListFilter{Status: "FAILED,COMPENSATE"}), "ri-l1-a", "ri-l1-b")
	eq("q", ids(ListFilter{Query: "l1-b"}), "ri-l1-b")
	eq("q wildcard is literal", ids(ListFilter{Query: "%"}), "ri_l1_%x")
	eq("q underscore is literal", ids(ListFilter{Query: "l1_"}), "ri_l1_%x")

	// the cluster is shown on the rows that have one
	items, _, err := s.ListInstances(ctx, ListFilter{TenantID: 51, Cluster: "cl-north", PageSize: 10})
	if err != nil || len(items) != 1 || items[0].ClusterRef != "cl-north" || items[0].ToDTO().ClusterRef != "cl-north" {
		t.Fatalf("cluster ref on rows: %+v, %v", items, err)
	}
}
