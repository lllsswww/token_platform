//go:build live

package controlplane

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"token_system/internal/catalog"
	"token_system/internal/inventory"
	"token_system/internal/observe"
	"token_system/internal/store"
	"token_system/internal/testdb"

	"github.com/redis/go-redis/v9"
)

// Needs a MySQL server (the database name in the DSN is only a prefix:
// internal/testdb creates a fresh database for the test and drops it afterwards),
// and optionally Redis:
//
//	MYSQL_DSN='root:token@tcp(127.0.0.1:13327)/live?parseTime=true&multiStatements=true&loc=Local'
//	TEST_REDIS_ADDR=127.0.0.1:16399
//	go test -tags live ./internal/controlplane -run AlertsLive -v
//
// The test counts every stuck job and every KYC row, which is only sound in a
// database nobody else writes to; that is what the per-test database is for.
//
// Seeds one failed job, one on-sale SKU without a price and a cluster whose
// collector went quiet, runs the real gathering against MySQL and checks that
// every matching rule fires, then fixes each cause and checks they all go away.
// With TEST_REDIS_ADDR it also drives evalAlerts and reads the Redis hash.
func TestAlertsLiveRulesFireAndRecover(t *testing.T) {
	st, err := store.Open(testdb.MySQL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(); err != nil {
		t.Fatal(err)
	}
	const cluster = "live2c-c1"
	const skuCode = "sku-live2c"
	clean := func() {
		for _, q := range []string{
			"DELETE FROM provisioning_job WHERE order_id LIKE 'live2c-ctl-%'",
			"DELETE FROM resource_sku WHERE sku_code = '" + skuCode + "'",
			"DELETE FROM cluster_storage WHERE cluster_ref = '" + cluster + "'",
			"DELETE FROM cluster_network WHERE cluster_ref = '" + cluster + "'",
			"DELETE FROM cluster_gpu WHERE cluster_ref = '" + cluster + "'",
		} {
			if _, err := st.DB.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	}
	clean()
	defer clean()

	ctx := context.Background()
	now := time.Now()
	book := &inventory.DB{SQL: st.DB}
	report := func(observed time.Time) {
		t.Helper()
		err := book.Apply(ctx, inventory.Report{
			ClusterRef: cluster,
			ObservedAt: observed,
			Storage:    []inventory.StorageTarget{{StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 5000, CapacityFreeGB: 4000, Reachable: true}},
			Network:    []inventory.NetworkTarget{{Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 10000, Healthy: true}},
			GPUs:       []inventory.GPUDevice{{UUID: "live2c-g1", NodeName: "node-a", Model: "Live2C", MemoryGB: 80, Status: "idle"}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// the collector last reported 3 minutes ago: past 2 x MaxAge (the default limit)
	report(now.Add(-3 * time.Minute))

	// a job that failed 30 minutes ago and was never touched again
	if _, err := st.DB.Exec(`
		INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, updated_at)
		VALUES ('prov-live2c-ctl-1', 'live2c-ctl-1', 9400, '{}', 'FAILED', ?)`, now.Add(-30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	// an on-sale subscription SKU with no price
	if _, err := st.DB.Exec(`
		INSERT INTO resource_sku (sku_code, name, resource_type, delivery_mode, spec_json, billing_mode, bill_unit, status, audience)
		VALUES (?, 'live2c', 'storage', 'auto', '{"capacity_gb":100}', 'subscription', 'month', 'on_sale', 'all')`, skuCode); err != nil {
		t.Fatalf("seed sku: %v", err)
	}

	s := &Server{Store: st, Catalog: catalog.NewService(catalog.NewStore(st.DB))}
	var rdb *redis.Client
	if addr := os.Getenv("TEST_REDIS_ADDR"); addr != "" {
		rdb = redis.NewClient(&redis.Options{Addr: addr})
		t.Cleanup(func() { _ = rdb.Close() }) // registered first, so it runs after the restore below
		if err := rdb.Ping(ctx).Err(); err != nil {
			t.Fatalf("redis: %v", err)
		}
		// observe.KeyAlerts is one fixed key: put back what was there instead of
		// leaving the Redis of whoever runs the test without their alerts
		saved, err := rdb.HGetAll(ctx, observe.KeyAlerts).Result()
		if err != nil {
			t.Fatalf("redis: %v", err)
		}
		t.Cleanup(func() {
			rdb.Del(ctx, observe.KeyAlerts)
			if len(saved) > 0 {
				fields := make(map[string]interface{}, len(saved))
				for k, v := range saved {
					fields[k] = v
				}
				rdb.HSet(ctx, observe.KeyAlerts, fields)
			}
		})
		rdb.Del(ctx, observe.KeyAlerts)
		s.Alerts = &observe.Alerts{RDB: rdb}
	}
	byID := func(alerts []observe.Alert) map[string]observe.Alert {
		m := map[string]observe.Alert{}
		for _, a := range alerts {
			m[a.ID] = a
		}
		return m
	}
	fresh := func() resourceView {
		s.resourceCache = resourceAlertCache{}
		return s.resourceSnapshot()
	}

	// 1. every seeded cause is reported, each with a link and a runbook
	started := time.Now()
	view := fresh()
	t.Logf("resource rules, cold gather: %v", time.Since(started))
	got := byID(view.Alerts)
	for _, id := range []string{"provisioning:stuck", "catalog:price-missing", "inventory:stale:" + cluster} {
		a, ok := got[id]
		if !ok {
			t.Fatalf("alert %s did not fire; got %v", id, ids(view.Alerts))
		}
		if a.Link == "" || a.Runbook == "" || a.Source != AlertSourceResource {
			t.Fatalf("alert %s = %+v", id, a)
		}
	}
	if !strings.Contains(got["catalog:price-missing"].Detail, skuCode) || got["catalog:price-missing"].Link != "/catalog?pricing="+skuCode {
		t.Fatalf("price alert = %+v", got["catalog:price-missing"])
	}
	var todoIDs []string
	for _, td := range view.Todos {
		todoIDs = append(todoIDs, td.ID)
	}
	if !strings.Contains(strings.Join(todoIDs, ","), "todo:provisioning") {
		t.Fatalf("todos = %v, want the failed job counted", todoIDs)
	}
	// the cached view is served without another round of queries
	started = time.Now()
	s.resourceSnapshot()
	t.Logf("resource rules, cached: %v", time.Since(started))

	// liveAlerts before 2C was the platform checks alone; compare it with the whole
	started = time.Now()
	s.platformAlerts(ctx)
	t.Logf("platform checks alone (liveAlerts as it was before 2C): %v", time.Since(started))
	started = time.Now()
	live := s.liveAlerts(ctx)
	t.Logf("liveAlerts (platform checks + cached resource rules): %v, %d alerts", time.Since(started), len(live))

	// 2. evalAlerts publishes them per source; Redis holds both owners
	if rdb != nil {
		s.evalAlerts(ctx)
		raw, err := rdb.HGet(ctx, observe.KeyAlerts, "provisioning:stuck").Result()
		if err != nil || !strings.Contains(raw, `"source":"resource"`) || !strings.Contains(raw, `"link":"/provisioning"`) {
			t.Fatalf("redis copy of provisioning:stuck: %q %v", raw, err)
		}
	}

	// 3. fix every cause: the alerts disappear on the next evaluation
	if _, err := st.DB.Exec(`UPDATE provisioning_job SET status = 'ACTIVE' WHERE order_id = 'live2c-ctl-1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE resource_sku SET status = 'off_sale' WHERE sku_code = ?`, skuCode); err != nil {
		t.Fatal(err)
	}
	report(time.Now()) // the collector is back
	view = fresh()
	got = byID(view.Alerts)
	for _, id := range []string{"provisioning:stuck", "catalog:price-missing", "inventory:stale:" + cluster} {
		if _, still := got[id]; still {
			t.Fatalf("alert %s must be gone after its cause was fixed: %+v", id, got[id])
		}
	}
	if rdb != nil {
		s.evalAlerts(ctx)
		if n, _ := rdb.HExists(ctx, observe.KeyAlerts, "provisioning:stuck").Result(); n {
			t.Fatal("the Redis copy must be dropped once the rule recovers")
		}
	}

	// 4. a job idle for less than the limit is not yet an alert, and the limit is configuration
	if _, err := st.DB.Exec(`
		INSERT INTO provisioning_job (provisioning_id, order_id, tenant_id, plan_json, status, updated_at)
		VALUES ('prov-live2c-ctl-2', 'live2c-ctl-2', 9400, '{}', 'PARTIAL', ?)`, time.Now().Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, ok := byID(fresh().Alerts)["provisioning:stuck"]; ok {
		t.Fatal("a PARTIAL job idle for 10 minutes is inside the 15 minute limit")
	}
	s.AlertRules = AlertThresholds{ProvisioningStuck: 5 * time.Minute} // configuration only, no code change
	if _, ok := byID(fresh().Alerts)["provisioning:stuck"]; !ok {
		t.Fatal("with ALERT_PROVISIONING_STUCK=5m the same job must raise the alert")
	}
}
