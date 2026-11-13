package controlplane

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"token_system/internal/auth"
	"token_system/internal/catalog"
	"token_system/internal/inventory"
	"token_system/internal/observe"
	"token_system/internal/store"
)

var alertNow = time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)

func factsAt() resourceFacts { return resourceFacts{Now: alertNow} }

func ids(alerts []observe.Alert) []string {
	out := make([]string, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, a.ID)
	}
	return out
}

func onlyAlert(t *testing.T, alerts []observe.Alert) observe.Alert {
	t.Helper()
	if len(alerts) != 1 {
		t.Fatalf("want exactly one alert, got %v", ids(alerts))
	}
	return alerts[0]
}

func TestAlertProvisioningStuck(t *testing.T) {
	th := DefaultAlertThresholds()
	oldest := alertNow.Add(-95 * time.Minute)
	cases := []struct {
		name  string
		jobs  *catalog.StuckJobs
		fires bool
	}{
		{"source unreadable", nil, false},
		{"nothing stuck", &catalog.StuckJobs{ByStatus: map[string]int{}}, false},
		{"failed job stuck", &catalog.StuckJobs{Count: 1, Oldest: oldest, ByStatus: map[string]int{catalog.JobFailed: 1}}, true},
		{"partial job stuck", &catalog.StuckJobs{Count: 2, Oldest: oldest, ByStatus: map[string]int{catalog.JobPartial: 2}}, true},
		{"mixed", &catalog.StuckJobs{Count: 3, Oldest: oldest, ByStatus: map[string]int{catalog.JobFailed: 1, catalog.JobPartial: 2}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.StuckJobs = tc.jobs
			got := alertProvisioningStuck(f, th)
			if !tc.fires {
				if len(got) != 0 {
					t.Fatalf("must stay silent, got %v", ids(got))
				}
				return
			}
			a := onlyAlert(t, got)
			if a.ID != "provisioning:stuck" || a.Severity != "red" || a.Source != AlertSourceResource || a.Link != "/provisioning" || a.Runbook == "" {
				t.Fatalf("alert = %+v", a)
			}
			if a.Since != oldest.Format(time.RFC3339) {
				t.Fatalf("since = %s, want the oldest job's time %s", a.Since, oldest.Format(time.RFC3339))
			}
			if !strings.Contains(a.Detail, "超过 15 分钟没有处理") || !strings.Contains(a.Detail, "1 小时 35 分钟") {
				t.Fatalf("detail = %q", a.Detail)
			}
		})
	}
	// the threshold is read from configuration, not from the rule
	f := factsAt()
	f.StuckJobs = &catalog.StuckJobs{Count: 1, Oldest: oldest, ByStatus: map[string]int{catalog.JobFailed: 1}}
	th.ProvisioningStuck = 2 * time.Hour
	if d := onlyAlert(t, alertProvisioningStuck(f, th)).Detail; !strings.Contains(d, "超过 2 小时没有处理") {
		t.Fatalf("detail ignores the configured threshold: %q", d)
	}
}

func TestAlertGPUPools(t *testing.T) {
	pool := func(id int64, status string, capacity, used int) store.ComputePool {
		return store.ComputePool{ID: id, Name: "p", ClusterRef: "c1", GPUType: "A100", Status: status, Capacity: capacity, Used: used}
	}
	cases := []struct {
		name     string
		pct      int
		pools    []store.ComputePool
		have     bool
		severity string // "" = silent
	}{
		{"source unreadable", 90, []store.ComputePool{pool(1, store.PoolActive, 10, 10)}, false, ""},
		{"below the threshold", 90, []store.ComputePool{pool(1, store.PoolActive, 100, 89)}, true, ""},
		{"exactly at the threshold", 90, []store.ComputePool{pool(1, store.PoolActive, 100, 90)}, true, "yellow"},
		{"integer edge 9 of 10", 90, []store.ComputePool{pool(1, store.PoolActive, 10, 9)}, true, "yellow"},
		{"full is red", 90, []store.ComputePool{pool(1, store.PoolActive, 4, 4)}, true, "red"},
		{"over-committed is red", 90, []store.ComputePool{pool(1, store.PoolActive, 4, 6)}, true, "red"},
		{"maintenance pool ignored", 90, []store.ComputePool{pool(1, store.PoolMaintenance, 4, 4)}, true, ""},
		{"no capacity set ignored", 90, []store.ComputePool{pool(1, store.PoolActive, 0, 0)}, true, ""},
		{"configured limit 50", 50, []store.ComputePool{pool(1, store.PoolActive, 10, 5)}, true, "yellow"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.Pools, f.HavePools = tc.pools, tc.have
			th := DefaultAlertThresholds()
			th.CapacityPct = tc.pct
			got := alertGPUPools(f, th)
			if tc.severity == "" {
				if len(got) != 0 {
					t.Fatalf("must stay silent, got %v", ids(got))
				}
				return
			}
			a := onlyAlert(t, got)
			if a.ID != "gpu:pool:1" || a.Severity != tc.severity || a.Link != "/compute/pools" || a.Runbook == "" {
				t.Fatalf("alert = %+v", a)
			}
		})
	}
	f := factsAt()
	f.Pools = []store.ComputePool{pool(1, store.PoolActive, 100, 91), pool(2, store.PoolActive, 100, 10), pool(3, store.PoolActive, 8, 8)}
	f.HavePools = true
	got := alertGPUPools(f, DefaultAlertThresholds())
	if strings.Join(ids(got), ",") != "gpu:pool:1,gpu:pool:3" {
		t.Fatalf("one alert per pool in order, got %v", ids(got))
	}
	if !strings.Contains(got[0].Title, "91%") {
		t.Fatalf("title = %q", got[0].Title)
	}
}

// summaryAt builds a Summary through the real BuildSummary, so the ages the rule
// sees are the ones the inventory page would show.
func summaryAt(snap inventory.Snapshot) *inventory.Summary {
	sum := inventory.BuildSummary(snap, nil, alertNow, inventory.DefaultMaxAge, inventory.DefaultWatermarkPct)
	return &sum
}

func TestAlertInventoryStale(t *testing.T) {
	ago := func(sec int) time.Time { return alertNow.Add(-time.Duration(sec) * time.Second) }
	storage := func(cluster string, ageSec int) inventory.StorageTarget {
		return inventory.StorageTarget{ClusterRef: cluster, StorageClass: "vast", Protocol: "nfs", CapacityTotalGB: 1000, CapacityFreeGB: 500, Reachable: true, ObservedAt: ago(ageSec)}
	}
	network := func(cluster string, ageSec int) inventory.NetworkTarget {
		return inventory.NetworkTarget{ClusterRef: cluster, Fabric: "ib", NetworkID: "pk1", BandwidthMbps: 1000, Healthy: true, ObservedAt: ago(ageSec)}
	}
	gpu := func(cluster, node string, ageSec int) inventory.GPUDevice {
		return inventory.GPUDevice{ClusterRef: cluster, NodeName: node, UUID: cluster + node, Model: "A100", Status: "idle", ObservedAt: ago(ageSec)}
	}
	cases := []struct {
		name     string
		snap     inventory.Snapshot
		clusters string // comma-joined alert ids, "" = silent
	}{
		{"fresh data", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("c1", 5)}, GPUs: []inventory.GPUDevice{gpu("c1", "n1", 5)}}, ""},
		{"older than the allocation MaxAge but within the alert limit", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("c1", 90)}}, ""},
		{"exactly the limit is not stale", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("c1", 120)}}, ""},
		{"one second past the limit", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("c1", 121)}}, "inventory:stale:c1"},
		{"gpu only", inventory.Snapshot{GPUs: []inventory.GPUDevice{gpu("c1", "n1", 600)}}, "inventory:stale:c1"},
		{"network only", inventory.Snapshot{Network: []inventory.NetworkTarget{network("c2", 600)}}, "inventory:stale:c2"},
		{"two clusters, sorted", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("zz", 600), storage("aa", 600)}}, "inventory:stale:aa,inventory:stale:zz"},
		{"only the quiet cluster", inventory.Snapshot{Storage: []inventory.StorageTarget{storage("ok", 3), storage("quiet", 900)}}, "inventory:stale:quiet"},
		{"never observed", inventory.Snapshot{Storage: []inventory.StorageTarget{{ClusterRef: "c1", Reachable: true}}}, "inventory:stale:c1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.Inventory = summaryAt(tc.snap)
			got := alertInventoryStale(f, DefaultAlertThresholds())
			if strings.Join(ids(got), ",") != tc.clusters {
				t.Fatalf("alerts = %v, want %q", ids(got), tc.clusters)
			}
			for _, a := range got {
				if a.Severity != "yellow" || a.Source != AlertSourceResource || a.Link != "/compute/inventory" || a.Runbook == "" {
					t.Fatalf("alert = %+v", a)
				}
			}
		})
	}

	t.Run("detail counts every class and reports the oldest age", func(t *testing.T) {
		f := factsAt()
		f.Inventory = summaryAt(inventory.Snapshot{
			Storage: []inventory.StorageTarget{storage("c1", 300)},
			Network: []inventory.NetworkTarget{network("c1", 600)},
			GPUs:    []inventory.GPUDevice{gpu("c1", "n1", 200), gpu("c1", "n2", 200)},
		})
		a := onlyAlert(t, alertInventoryStale(f, DefaultAlertThresholds()))
		for _, want := range []string{"GPU 2 组", "存储 1 项", "网络 1 项", "超过 2 分钟没有更新", "最久已 10 分钟", "不参与分配"} {
			if !strings.Contains(a.Detail, want) {
				t.Fatalf("detail %q misses %q", a.Detail, want)
			}
		}
		// since is when the cluster last reported: the newest observation of the stale rows
		if a.Since != ago(200).Format(time.RFC3339) {
			t.Fatalf("since = %s, want %s", a.Since, ago(200).Format(time.RFC3339))
		}
	})
	t.Run("never reported says so", func(t *testing.T) {
		f := factsAt()
		f.Inventory = summaryAt(inventory.Snapshot{Storage: []inventory.StorageTarget{{ClusterRef: "c1", Reachable: true}}})
		a := onlyAlert(t, alertInventoryStale(f, DefaultAlertThresholds()))
		if !strings.Contains(a.Detail, "从未上报") || a.Since != alertNow.Format(time.RFC3339) {
			t.Fatalf("alert = %+v", a)
		}
	})
	t.Run("source unreadable", func(t *testing.T) {
		if got := alertInventoryStale(factsAt(), DefaultAlertThresholds()); len(got) != 0 {
			t.Fatalf("got %v", ids(got))
		}
	})
	t.Run("the limit is configuration", func(t *testing.T) {
		f := factsAt()
		f.Inventory = summaryAt(inventory.Snapshot{Storage: []inventory.StorageTarget{storage("c1", 200)}})
		th := DefaultAlertThresholds()
		th.InventoryStale = 5 * time.Minute
		if got := alertInventoryStale(f, th); len(got) != 0 {
			t.Fatalf("200s is inside a 5 minute limit, got %v", ids(got))
		}
		th.InventoryStale = 150 * time.Second
		if got := alertInventoryStale(f, th); len(got) != 1 {
			t.Fatalf("200s is past a 150s limit, got %v", ids(got))
		}
	})
}

func TestAlertLowSellable(t *testing.T) {
	st := func(cluster, class, state string, sellable, total int) inventory.StorageSummary {
		return inventory.StorageSummary{
			StorageTarget: inventory.StorageTarget{ClusterRef: cluster, StorageClass: class, Protocol: "nfs", CapacityTotalGB: total},
			SellableGB:    sellable,
			State:         state,
		}
	}
	nw := func(cluster, net, state string, sellable, total int) inventory.NetworkSummary {
		return inventory.NetworkSummary{
			NetworkTarget: inventory.NetworkTarget{ClusterRef: cluster, Fabric: "ib", NetworkID: net, BandwidthMbps: total},
			SellableMbps:  sellable,
			State:         state,
		}
	}
	cases := []struct {
		name    string
		storage []inventory.StorageSummary
		network []inventory.NetworkSummary
		pct     int
		want    string // "id:severity,..." in order, "" = silent
	}{
		{"plenty left", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 700, 5000)}, nil, 10, ""},
		{"exactly the share is not low", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 100, 1000)}, nil, 10, ""},
		{"one under the share", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 99, 1000)}, nil, 10, "inventory:low:storage:c1:yellow"},
		{"sold out is red", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 0, 1000)}, nil, 10, "inventory:low:storage:c1:red"},
		{"configured share 20", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 700, 5000)}, nil, 20, "inventory:low:storage:c1:yellow"},
		{"stale target is the stale rule's business", []inventory.StorageSummary{st("c1", "vast", inventory.StateStale, 0, 1000)}, nil, 10, ""},
		{"unreachable target is not out of stock", []inventory.StorageSummary{st("c1", "vast", inventory.StateUnreachable, 0, 1000)}, nil, 10, ""},
		{"detached target is not out of stock", []inventory.StorageSummary{st("c1", "vast", inventory.StateDetached, 0, 1000)}, nil, 10, ""},
		{"no capacity at all is not running low", []inventory.StorageSummary{st("c1", "vast", inventory.StateOK, 0, 0)}, nil, 10, ""},
		{"network low", nil, []inventory.NetworkSummary{nw("c1", "pk1", inventory.StateOK, 500, 10000)}, 10, "inventory:low:network:c1:yellow"},
		{"network sold out", nil, []inventory.NetworkSummary{nw("c1", "pk1", inventory.StateOK, 0, 10000)}, 10, "inventory:low:network:c1:red"},
		{"network unhealthy is not out of stock", nil, []inventory.NetworkSummary{nw("c1", "pk1", inventory.StateUnhealthy, 0, 10000)}, 10, ""},
		{"storage first, then network, clusters sorted",
			[]inventory.StorageSummary{st("b", "x", inventory.StateOK, 1, 1000), st("a", "x", inventory.StateOK, 1, 1000)},
			[]inventory.NetworkSummary{nw("a", "pk", inventory.StateOK, 1, 1000)}, 10,
			"inventory:low:storage:a:yellow,inventory:low:storage:b:yellow,inventory:low:network:a:yellow"},
		{"red if any target of the cluster is at zero",
			[]inventory.StorageSummary{st("c1", "a", inventory.StateOK, 5, 1000), st("c1", "b", inventory.StateOK, 0, 1000)}, nil, 10,
			"inventory:low:storage:c1:red"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.Inventory = &inventory.Summary{Storage: tc.storage, Network: tc.network}
			th := DefaultAlertThresholds()
			th.LowSellablePct = tc.pct
			got := alertLowSellable(f, th)
			var parts []string
			for _, a := range got {
				parts = append(parts, a.ID+":"+a.Severity)
				if a.Link != "/compute/inventory" || a.Runbook == "" || a.Source != AlertSourceResource {
					t.Fatalf("alert = %+v", a)
				}
			}
			if strings.Join(parts, ",") != tc.want {
				t.Fatalf("alerts = %v, want %q", parts, tc.want)
			}
		})
	}
	t.Run("detail is capped at three targets", func(t *testing.T) {
		f := factsAt()
		f.Inventory = &inventory.Summary{Storage: []inventory.StorageSummary{
			st("c1", "a", inventory.StateOK, 1, 1000), st("c1", "b", inventory.StateOK, 1, 1000),
			st("c1", "c", inventory.StateOK, 1, 1000), st("c1", "d", inventory.StateOK, 1, 1000),
		}}
		a := onlyAlert(t, alertLowSellable(f, DefaultAlertThresholds()))
		if strings.Count(a.Detail, "可售 ") != 3 || !strings.Contains(a.Detail, "共 4 项") || !strings.Contains(a.Detail, "低于总量的 10%") {
			t.Fatalf("detail = %q", a.Detail)
		}
	})
	t.Run("source unreadable", func(t *testing.T) {
		if got := alertLowSellable(factsAt(), DefaultAlertThresholds()); len(got) != 0 {
			t.Fatalf("got %v", ids(got))
		}
	})
}

func TestAlertPriceMissing(t *testing.T) {
	list := func(n int) []catalog.PricelessSKU {
		out := make([]catalog.PricelessSKU, n)
		for i := range out {
			out[i] = catalog.PricelessSKU{SKUCode: string(rune('a'+i)) + "-sku", Name: "N" + string(rune('a'+i)), PriceStatus: catalog.PriceStatusExpired}
		}
		return out
	}
	cases := []struct {
		name string
		have bool
		skus []catalog.PricelessSKU
		fire bool
	}{
		{"source unreadable", false, list(2), false},
		{"every on-sale SKU priced", true, nil, false},
		{"one SKU", true, list(1), true},
		{"several SKUs", true, list(5), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.Priceless, f.HavePriceless = tc.skus, tc.have
			got := alertPriceMissing(f, DefaultAlertThresholds())
			if !tc.fire {
				if len(got) != 0 {
					t.Fatalf("got %v", ids(got))
				}
				return
			}
			a := onlyAlert(t, got)
			if a.ID != "catalog:price-missing" || a.Severity != "red" || a.Link != "/catalog?pricing=a-sku" || a.Runbook == "" {
				t.Fatalf("alert = %+v", a)
			}
			if !strings.Contains(a.Detail, "已过期") || !strings.Contains(a.Detail, "Na（a-sku）") {
				t.Fatalf("detail = %q", a.Detail)
			}
		})
	}
	f := factsAt()
	f.Priceless, f.HavePriceless = list(5), true
	d := onlyAlert(t, alertPriceMissing(f, DefaultAlertThresholds())).Detail
	if !strings.Contains(d, "5 个在售包月商品") || strings.Contains(d, "Nd") || !strings.HasSuffix(d, "…") {
		t.Fatalf("a long list is cut after three: %q", d)
	}
}

func TestAlertComputeOffline(t *testing.T) {
	cases := []struct {
		name                        string
		configured, checked, online bool
		fire                        bool
	}{
		{"not configured is not an outage", false, false, false, false},
		{"not asked", true, false, false, false},
		{"online", true, true, true, false},
		{"configured but silent", true, true, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.ComputeConfigured, f.ComputeChecked, f.ComputeOnline = tc.configured, tc.checked, tc.online
			got := alertComputeOffline(f, DefaultAlertThresholds())
			if !tc.fire {
				if len(got) != 0 {
					t.Fatalf("got %v", ids(got))
				}
				return
			}
			a := onlyAlert(t, got)
			if a.ID != "compute:offline" || a.Severity != "red" || a.Link != "/compute/pools" || a.Runbook == "" || !strings.Contains(a.Detail, "node_ready=false") {
				t.Fatalf("alert = %+v", a)
			}
		})
	}
}

func TestAlertKYCBacklog(t *testing.T) {
	oldest := alertNow.Add(-50 * time.Hour)
	cases := []struct {
		name string
		kyc  *store.KYCBacklog
		fire bool
	}{
		{"source unreadable", nil, false},
		{"nobody waiting", &store.KYCBacklog{}, false},
		{"waiting but not overdue", &store.KYCBacklog{Open: 4, Overdue: 0, Oldest: alertNow.Add(-time.Hour)}, false},
		{"one overdue", &store.KYCBacklog{Open: 4, Overdue: 1, Oldest: oldest}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := factsAt()
			f.KYC = tc.kyc
			got := alertKYCBacklog(f, DefaultAlertThresholds())
			if !tc.fire {
				if len(got) != 0 {
					t.Fatalf("got %v", ids(got))
				}
				return
			}
			a := onlyAlert(t, got)
			if a.ID != "kyc:backlog" || a.Severity != "yellow" || a.Link != "/kyc-review" || a.Runbook == "" || a.Since != oldest.Format(time.RFC3339) {
				t.Fatalf("alert = %+v", a)
			}
			for _, want := range []string{"1 份实名认证超过 24 小时没有审核", "待审共 4 份", "最久已等待 2 天"} {
				if !strings.Contains(a.Detail, want) {
					t.Fatalf("detail %q misses %q", a.Detail, want)
				}
			}
		})
	}
}

func TestResourceTodos(t *testing.T) {
	stats := func(failed, rolled, partial, active int) *catalog.JobStats {
		return &catalog.JobStats{ByStatus: map[string]int{catalog.JobFailed: failed, catalog.JobRolledBack: rolled, catalog.JobPartial: partial, catalog.JobActive: active}}
	}
	cases := []struct {
		name string
		f    resourceFacts
		want string // "id:severity,..."
	}{
		{"nothing collected", factsAt(), ""},
		{"healthy platform", resourceFacts{JobStats: stats(0, 0, 0, 40), KYC: &store.KYCBacklog{}}, ""},
		{"failed, rolled back and partial all count", resourceFacts{JobStats: stats(2, 3, 4, 40)}, "todo:provisioning:red"},
		{"kyc waiting, none overdue, still a todo", resourceFacts{KYC: &store.KYCBacklog{Open: 2}}, "todo:kyc:yellow"},
		{"both", resourceFacts{JobStats: stats(1, 0, 0, 0), KYC: &store.KYCBacklog{Open: 1}}, "todo:provisioning:red,todo:kyc:yellow"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var parts []string
			for _, td := range resourceTodos(tc.f) {
				parts = append(parts, td.ID+":"+td.Severity)
				if td.Text == "" || td.Link == "" {
					t.Fatalf("todo = %+v", td)
				}
			}
			if strings.Join(parts, ",") != tc.want {
				t.Fatalf("todos = %v, want %q", parts, tc.want)
			}
		})
	}
	todos := resourceTodos(resourceFacts{JobStats: stats(2, 3, 4, 0)})
	if todos[0].Text != "9 个开通任务失败或需要处理" {
		t.Fatalf("text = %q", todos[0].Text)
	}
	// a platform operator can act on these, so none may point at a tenant-only page
	for _, td := range resourceTodos(resourceFacts{JobStats: stats(1, 0, 0, 0), KYC: &store.KYCBacklog{Open: 1}}) {
		if strings.Contains(td.Link, "/orders") {
			t.Fatalf("todo %s links to a tenant-only page: %s", td.ID, td.Link)
		}
	}
}

func TestBuildResourceViewRunsEveryRule(t *testing.T) {
	f := factsAt()
	f.StuckJobs = &catalog.StuckJobs{Count: 1, Oldest: alertNow.Add(-time.Hour), ByStatus: map[string]int{catalog.JobFailed: 1}}
	f.Pools = []store.ComputePool{{ID: 1, Name: "p", Status: store.PoolActive, Capacity: 4, Used: 4}}
	f.HavePools = true
	f.Inventory = &inventory.Summary{
		Storage: []inventory.StorageSummary{
			{StorageTarget: inventory.StorageTarget{ClusterRef: "c1", CapacityTotalGB: 1000, ObservedAt: alertNow.Add(-time.Hour)}, AgeSec: 3600, State: inventory.StateStale},
			{StorageTarget: inventory.StorageTarget{ClusterRef: "c2", CapacityTotalGB: 1000}, SellableGB: 1, State: inventory.StateOK},
		},
	}
	f.Priceless, f.HavePriceless = []catalog.PricelessSKU{{SKUCode: "s1", PriceStatus: catalog.PriceStatusUnpublished}}, true
	f.ComputeConfigured, f.ComputeChecked = true, true
	f.KYC = &store.KYCBacklog{Open: 1, Overdue: 1, Oldest: alertNow.Add(-30 * time.Hour)}
	f.JobStats = &catalog.JobStats{ByStatus: map[string]int{catalog.JobFailed: 1}}

	view := buildResourceView(f, AlertThresholds{})
	want := "provisioning:stuck,gpu:pool:1,inventory:stale:c1,inventory:low:storage:c2,catalog:price-missing,compute:offline,kyc:backlog"
	if got := strings.Join(ids(view.Alerts), ","); got != want {
		t.Fatalf("alerts = %s\nwant     %s", got, want)
	}
	seen := map[string]bool{}
	for _, a := range view.Alerts {
		if seen[a.ID] {
			t.Fatalf("duplicate id %s", a.ID)
		}
		seen[a.ID] = true
		if a.Source != AlertSourceResource || a.Link == "" || a.Runbook == "" || a.Title == "" || a.Detail == "" {
			t.Fatalf("incomplete alert %+v", a)
		}
		if a.Severity != "red" && a.Severity != "yellow" {
			t.Fatalf("severity %q", a.Severity)
		}
		since, err1 := time.Parse(time.RFC3339, a.Since)
		until, err2 := time.Parse(time.RFC3339, a.Until)
		if err1 != nil || err2 != nil || since.After(alertNow) || !until.After(alertNow) {
			t.Fatalf("since/until of %s: %s / %s", a.ID, a.Since, a.Until)
		}
	}
	if len(view.Todos) != 2 {
		t.Fatalf("todos = %+v", view.Todos)
	}
	if empty := buildResourceView(factsAt(), AlertThresholds{}); len(empty.Alerts) != 0 || empty.Alerts == nil {
		t.Fatalf("no facts must give an empty, non-nil list: %#v", empty.Alerts)
	}
}

func TestAlertThresholdDefaults(t *testing.T) {
	got := AlertThresholds{}.withDefaults()
	want := AlertThresholds{ProvisioningStuck: 15 * time.Minute, CapacityPct: 90, InventoryStale: 2 * time.Minute, LowSellablePct: 10, KYCBacklog: 24 * time.Hour}
	if got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}
	custom := AlertThresholds{ProvisioningStuck: time.Minute, CapacityPct: 75, InventoryStale: time.Hour, LowSellablePct: 25, KYCBacklog: time.Hour}
	if custom.withDefaults() != custom {
		t.Fatal("configured values must not be replaced by defaults")
	}
	if neg := (AlertThresholds{CapacityPct: -5, ProvisioningStuck: -time.Second}).withDefaults(); neg.CapacityPct != 90 || neg.ProvisioningStuck != 15*time.Minute {
		t.Fatalf("negative values must fall back: %+v", neg)
	}
	if DefaultAlertThresholds().InventoryStale < 2*inventory.DefaultMaxAge {
		t.Fatal("the stale limit must be at least twice the allocation MaxAge")
	}
}

func TestHumanDuration(t *testing.T) {
	cases := map[time.Duration]string{
		0:                               "不到 1 分钟",
		59 * time.Second:                "不到 1 分钟",
		time.Minute:                     "1 分钟",
		59*time.Minute + 59*time.Second: "59 分钟",
		time.Hour:                       "1 小时",
		95 * time.Minute:                "1 小时 35 分钟",
		47 * time.Hour:                  "47 小时",
		48 * time.Hour:                  "2 天",
		72*time.Hour + 5*time.Hour:      "3 天",
	}
	for d, want := range cases {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

// --- cache ---

func newCacheServer(clock *time.Time, calls *int32) *Server {
	s := &Server{}
	s.clock = func() time.Time { return *clock }
	s.resourceGather = func(context.Context) resourceFacts {
		atomic.AddInt32(calls, 1)
		f := factsAt()
		f.ComputeConfigured, f.ComputeChecked = true, true
		return f
	}
	return s
}

func TestResourceSnapshotIsCachedForAtMost30Seconds(t *testing.T) {
	clock := alertNow
	var calls int32
	s := newCacheServer(&clock, &calls)

	first := s.resourceSnapshot()
	if len(first.Alerts) != 1 || calls != 1 {
		t.Fatalf("first call: alerts=%v calls=%d", ids(first.Alerts), calls)
	}
	clock = alertNow.Add(29 * time.Second)
	s.resourceSnapshot()
	if calls != 1 {
		t.Fatalf("29s later the cached view must be reused, calls=%d", calls)
	}
	clock = alertNow.Add(alertCacheTTL)
	s.resourceSnapshot()
	if calls != 2 {
		t.Fatalf("at 30s the view must be recomputed, calls=%d", calls)
	}
	if alertCacheTTL > 30*time.Second {
		t.Fatalf("alertCacheTTL = %v, the spec allows at most 30s", alertCacheTTL)
	}
	// a clock that jumps back must not freeze the cache
	clock = alertNow.Add(-time.Hour)
	s.resourceSnapshot()
	if calls != 3 {
		t.Fatalf("a backwards clock must force a refresh, calls=%d", calls)
	}
}

func TestResourceSnapshotGathersOnceForConcurrentCallers(t *testing.T) {
	clock := alertNow
	var calls int32
	s := newCacheServer(&clock, &calls)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.resourceSnapshot()
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("32 concurrent callers caused %d gathering rounds, want 1", calls)
	}
}

func TestAlertRecoversWhenTheCauseGoes(t *testing.T) {
	clock := alertNow
	var calls int32
	down := true
	s := &Server{}
	s.clock = func() time.Time { return clock }
	s.resourceGather = func(context.Context) resourceFacts {
		atomic.AddInt32(&calls, 1)
		f := factsAt()
		f.ComputeConfigured, f.ComputeChecked, f.ComputeOnline = true, true, !down
		return f
	}
	if got := ids(s.resourceSnapshot().Alerts); len(got) != 1 || got[0] != "compute:offline" {
		t.Fatalf("while down: %v", got)
	}
	down = false
	clock = alertNow.Add(alertCacheTTL + time.Second)
	if got := s.resourceSnapshot().Alerts; len(got) != 0 {
		t.Fatalf("after recovery the alert must be gone, got %v", ids(got))
	}
}

// --- through the real HTTP stack, with canned database rows ---

func TestAlertsEndpointCarriesResourceAlertsLinksAndTodos(t *testing.T) {
	s, get := cannedServer(t, []string{"alert.read"}, auth.DataScope{Type: "platform"})
	// the canned pool is 1 of 2 cards used; the canned vast target has 700 of 5000 GB sellable
	s.AlertRules = AlertThresholds{CapacityPct: 50, LowSellablePct: 20}
	code, body := get(http.MethodGet, "/api/v1/alerts")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	byID := map[string]map[string]any{}
	for _, it := range body["items"].([]any) {
		m := it.(map[string]any)
		byID[m["id"].(string)] = m
	}
	for id, link := range map[string]string{
		"gpu:pool:1":               "/compute/pools",
		"inventory:stale:c1":       "/compute/inventory",
		"inventory:low:storage:c1": "/compute/inventory",
	} {
		a, ok := byID[id]
		if !ok {
			t.Fatalf("alert %s missing from %v", id, body["items"])
		}
		if a["link"] != link || a["runbook"] == "" || a["runbook"] == nil || a["source"] != AlertSourceResource {
			t.Fatalf("alert %s = %v", id, a)
		}
	}
	// platform dependency alerts carry a link too (the canned Redis is absent)
	if a, ok := byID["redis:down"]; !ok || a["link"] != "/health" || a["runbook"] == nil || a["source"] != AlertSourceControlplane {
		t.Fatalf("redis:down = %v", a)
	}
	if _, ok := body["todos"].([]any); !ok {
		t.Fatalf("todos must be a list, got %#v", body["todos"])
	}
	if asInt(t, body["total"]) != len(body["items"].([]any)) {
		t.Fatalf("total %v != items %d", body["total"], len(body["items"].([]any)))
	}
}

func TestAlertsEndpointStaysQuietAtDefaultsForHealthyCannedData(t *testing.T) {
	_, get := cannedServer(t, []string{"alert.read"}, auth.DataScope{Type: "platform"})
	_, body := get(http.MethodGet, "/api/v1/alerts")
	for _, it := range body["items"].([]any) {
		m := it.(map[string]any)
		if m["id"] == "gpu:pool:1" || m["id"] == "inventory:low:storage:c1" {
			t.Fatalf("default thresholds (90%% / 10%%) must not fire for 50%% used and 14%% sellable: %v", m)
		}
	}
}

func TestAlertsEndpointHidesResourceAlertsFromTenantSessions(t *testing.T) {
	tid := int64(9)
	s, get := cannedServer(t, []string{"alert.read"}, auth.DataScope{Type: "tenant", TenantID: &tid})
	s.AlertRules = AlertThresholds{CapacityPct: 50, LowSellablePct: 20}
	code, body := get(http.MethodGet, "/api/v1/alerts")
	if code != http.StatusOK {
		t.Fatalf("status %d body %v", code, body)
	}
	for _, it := range body["items"].([]any) {
		if it.(map[string]any)["source"] == AlertSourceResource {
			t.Fatalf("tenant session must not see platform resource alerts: %v", it)
		}
	}
	if todos := body["todos"].([]any); len(todos) != 0 {
		t.Fatalf("tenant session must not get platform todos: %v", todos)
	}
}

func TestHealthFiringCountIncludesResourceAlerts(t *testing.T) {
	s, get := cannedServer(t, []string{"health.read"}, auth.DataScope{Type: "platform"})
	_, base := get(http.MethodGet, "/api/v1/health")
	s.AlertRules = AlertThresholds{CapacityPct: 50, LowSellablePct: 20}
	s.resourceCache = resourceAlertCache{} // drop the view cached by the first request
	_, more := get(http.MethodGet, "/api/v1/health")
	if asInt(t, more["firing"]) <= asInt(t, base["firing"]) {
		t.Fatalf("firing %v -> %v, lowering the thresholds must raise it", base["firing"], more["firing"])
	}
	if more["kafka_configured"] != false {
		t.Fatalf("kafka_configured = %v, the canned server has no brokers", more["kafka_configured"])
	}
}

func TestKafkaNotConfiguredIsNotAnAlert(t *testing.T) {
	s, _ := cannedServer(t, []string{"alert.read"}, auth.DataScope{Type: "platform"})
	for _, a := range s.platformAlerts(context.Background()) {
		if a.ID == "kafka:down" {
			t.Fatalf("running without Kafka is a deployment choice, not an outage: %+v", a)
		}
	}
	s.KafkaBrokers = []string{"127.0.0.1:1"}
	found := false
	for _, a := range s.platformAlerts(context.Background()) {
		if a.ID == "kafka:down" {
			found = a.Link == "/pipeline" && a.Runbook != ""
		}
	}
	if !found {
		t.Fatal("configured brokers that cannot be reached must raise kafka:down with a link")
	}
}
