//go:build live

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"token_system/internal/compute"
	"token_system/internal/notify"

	"github.com/shopspring/decimal"
)

// Needs a MySQL server (see job_list_live_test.go for the DSN):
//
//	go test -tags live ./internal/catalog -run LiveProvisionLeftovers -v
//
// Follow-ups of batch 2B: a saved plan keeps its quantity on every path, and a
// compute instance that backs another order is never released by this job.

// A 2-unit order gives 2 units of stock back when its resource is released, not 1.
func TestLiveProvisionLeftoversReleaseGivesBackThePlannedQuantity(t *testing.T) {
	e := newForceEnv(t)
	e.job(41, "prov-q1", JobActive, "", fixInst{id: "ri-q1-sto", typ: "storage", status: InstRunning})
	before := e.stock()
	if _, err := e.svc.ReleaseInstance(context.Background(), "ri-q1-sto"); err != nil {
		t.Fatal(err)
	}
	if got := e.stock(); got != before+2 {
		t.Fatalf("stock %d -> %d, want +2 (the plan says quantity 2)", before, got)
	}
}

// A PARTIAL job being retried gives back what it reserved, with the real quantity.
func TestLiveProvisionLeftoversPartialRestoreUsesThePlannedQuantity(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(42, "prov-q2", JobPartial, "undo failed", fixInst{id: "ri-q2-sto", typ: "storage", status: InstCompensate})
	cur, err := e.svc.Store.GetJob(ctx, "prov-q2")
	if err != nil {
		t.Fatal(err)
	}
	skus, err := e.svc.Store.ListSKUs(ctx, "", "")
	if err != nil {
		t.Fatal(err)
	}
	byCode := map[string]SKU{}
	for _, sku := range skus {
		byCode[sku.SKUCode] = sku
	}
	before := e.stock()
	if err := e.svc.restorePartialStock(ctx, cur, hydratedPlan(cur.PlanJSON), byCode); err != nil {
		t.Fatal(err)
	}
	if got := e.stock(); got != before+2 {
		t.Fatalf("stock %d -> %d, want +2", before, got)
	}
}

// sharedCompute hands back an instance id that already backs another order, the
// way an old compute service that ignores "exclusive" would.
type sharedCompute struct {
	id       string
	hints    []compute.Hints
	released []string
}

func (s *sharedCompute) Allocate(_ context.Context, _ string, h compute.Hints) (string, json.RawMessage, error) {
	s.hints = append(s.hints, h)
	return s.id, json.RawMessage(`{}`), nil
}

func (s *sharedCompute) Release(_ context.Context, id string) error {
	s.released = append(s.released, id)
	return nil
}

func TestLiveProvisionLeftoversSharedComputeInstanceIsRefusedNotReleased(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.job(43, "prov-q3-a", JobActive, "", fixInst{id: "ci-shared", typ: "compute", status: InstRunning})
	e.job(44, "prov-q3-b", JobProvisioning, "")
	sc := &sharedCompute{id: "ci-shared"}
	e.svc.Compute = sc

	_, undo, err := e.svc.createOne(ctx, Job{ProvisioningID: "prov-q3-b", TenantID: 44},
		PlanItem{SKUCode: "gpu-fr", Quantity: decimal.NewFromInt(1)}, SKU{SKUCode: "gpu-fr", ResourceType: TypeCompute})
	if err == nil || !errors.Is(err, ErrInventory) {
		t.Fatalf("err = %v, want ErrInventory", err)
	}
	if undo != nil {
		if uerr := undo(); uerr != nil {
			t.Fatal(uerr)
		}
	}
	if len(sc.released) != 0 {
		t.Fatalf("released %v: another order's instance must not be stopped by this job", sc.released)
	}
	if len(sc.hints) != 1 || !sc.hints[0].Exclusive {
		t.Fatalf("hints = %+v, a customer order must ask for an exclusive instance", sc.hints)
	}
	if got := e.status("resource_instance", "", "ci-shared"); got != InstRunning {
		t.Fatalf("the other order's instance is %s, want RUNNING", got)
	}
}

// A notice the database refuses (tenant missing) must not look delivered, while a
// repeat of a stored one stays a quiet success.
func TestLiveProvisionLeftoversEmitTellsDroppedFromRepeated(t *testing.T) {
	e := newForceEnv(t)
	ctx := context.Background()
	e.exec(`INSERT IGNORE INTO tenant (id, name) VALUES (45, 'leftover-tenant')`)

	ok, _ := notify.ForceReleaseEvent(45, "prov-n1", "order-n1", frReason)
	if err := e.svc.Notices.Emit(ctx, ok); err != nil {
		t.Fatalf("first emit: %v", err)
	}
	if err := e.svc.Notices.Emit(ctx, ok); err != nil {
		t.Fatalf("a repeat of a stored event is not an error: %v", err)
	}
	if n := e.count(`SELECT COUNT(*) FROM notify_event WHERE dedup_key = ?`, ok.DedupKey); n != 1 {
		t.Fatalf("stored %d rows, want 1", n)
	}

	lost, _ := notify.ForceReleaseEvent(987654, "prov-n2", "order-n2", frReason)
	if err := e.svc.Notices.Emit(ctx, lost); !errors.Is(err, notify.ErrEventDropped) {
		t.Fatalf("emit for a missing tenant = %v, want ErrEventDropped", err)
	}
}
