package controlplane

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"token_system/internal/catalog"
	"token_system/internal/inventory"
	"token_system/internal/observe"
	"token_system/internal/store"
)

// Resource-side alert rules (batch 2C).
//
// The rules are pure functions over resourceFacts, so every threshold edge can
// be tested without a database. gatherResourceFacts is the only part that does
// I/O; its result is cached for at most alertCacheTTL because liveAlerts runs on
// every health, alerts and 10-second evaluation tick.
//
// A source that cannot be read (database error, timeout) leaves its field nil
// and its rule silent for that round: an unreadable source is logged, never
// reported as a made-up alert.

const (
	// alertCacheTTL bounds how stale a resource alert can be. Do not raise it
	// above 30 seconds.
	alertCacheTTL = 30 * time.Second
	// alertGatherTimeout bounds one gathering round; sources run in parallel.
	alertGatherTimeout = 2500 * time.Millisecond

	// AlertSourceResource tags alerts raised by the resource rules, next to
	// "controlplane" for platform dependencies, so the alert page can filter.
	AlertSourceResource = "resource"
	// AlertSourceControlplane tags alerts about the platform's own dependencies.
	AlertSourceControlplane = "controlplane"

	alertUntil = 2 * time.Minute
)

// AlertThresholds are the tunable limits of the resource rules. A zero or
// negative field means "use the default". They come from the environment
// (see appconf): ALERT_PROVISIONING_STUCK, CAPACITY_ALERT_PCT,
// INVENTORY_STALE_ALERT, INVENTORY_LOW_SELLABLE_PCT, KYC_BACKLOG_ALERT.
type AlertThresholds struct {
	// ProvisioningStuck: a FAILED or PARTIAL job untouched this long raises the alert.
	ProvisioningStuck time.Duration
	// CapacityPct: an active GPU pool at or above this share of its capacity raises the alert.
	CapacityPct int
	// InventoryStale: reported data older than this raises the "collector offline"
	// alert. It should be at least twice the allocation MaxAge (default 1 minute),
	// so a single missed report does not page anyone.
	InventoryStale time.Duration
	// LowSellablePct: a storage or network target whose sellable amount is below
	// this share of its total capacity raises the alert.
	LowSellablePct int
	// KYCBacklog: a KYC application waiting this long for review raises the alert.
	KYCBacklog time.Duration
}

// DefaultAlertThresholds is what the zero value resolves to.
func DefaultAlertThresholds() AlertThresholds {
	return AlertThresholds{
		ProvisioningStuck: 15 * time.Minute,
		CapacityPct:       90,
		InventoryStale:    2 * inventory.DefaultMaxAge,
		LowSellablePct:    10,
		KYCBacklog:        24 * time.Hour,
	}
}

func (t AlertThresholds) withDefaults() AlertThresholds {
	d := DefaultAlertThresholds()
	if t.ProvisioningStuck <= 0 {
		t.ProvisioningStuck = d.ProvisioningStuck
	}
	if t.CapacityPct <= 0 {
		t.CapacityPct = d.CapacityPct
	}
	if t.InventoryStale <= 0 {
		t.InventoryStale = d.InventoryStale
	}
	if t.LowSellablePct <= 0 {
		t.LowSellablePct = d.LowSellablePct
	}
	if t.KYCBacklog <= 0 {
		t.KYCBacklog = d.KYCBacklog
	}
	return t
}

func (s *Server) alertThresholds() AlertThresholds {
	return s.AlertRules.withDefaults()
}

// Todo is one actionable item for the dashboard. Unlike an alert it is not a
// fault: it counts work waiting for an operator. Severity is red, yellow or info.
type Todo struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Link     string `json:"link,omitempty"`
	Severity string `json:"severity"`
}

// resourceFacts is everything the rules read. A nil pointer or false flag means
// "not collected": the matching rules stay silent.
type resourceFacts struct {
	Now time.Time

	StuckJobs *catalog.StuckJobs // FAILED/PARTIAL jobs older than ProvisioningStuck
	JobStats  *catalog.JobStats  // all jobs by status (todo counts)

	Pools     []store.ComputePool
	HavePools bool

	Inventory *inventory.Summary

	Priceless     []catalog.PricelessSKU
	HavePriceless bool

	ComputeConfigured bool
	ComputeChecked    bool // Health was actually asked
	ComputeOnline     bool

	KYC *store.KYCBacklog
}

// resourceView is the evaluated result: alerts plus dashboard todos.
type resourceView struct {
	Alerts []observe.Alert
	Todos  []Todo
}

// buildResourceView runs every rule over the facts. The order of the result is
// stable: rule order, then a fixed order inside each rule.
func buildResourceView(f resourceFacts, th AlertThresholds) resourceView {
	th = th.withDefaults()
	alerts := []observe.Alert{}
	alerts = append(alerts, alertProvisioningStuck(f, th)...)
	alerts = append(alerts, alertGPUPools(f, th)...)
	alerts = append(alerts, alertInventoryStale(f, th)...)
	alerts = append(alerts, alertLowSellable(f, th)...)
	alerts = append(alerts, alertPriceMissing(f, th)...)
	alerts = append(alerts, alertComputeOffline(f, th)...)
	alerts = append(alerts, alertKYCBacklog(f, th)...)
	return resourceView{Alerts: alerts, Todos: resourceTodos(f)}
}

func newResourceAlert(f resourceFacts, id, severity, title, detail, link, runbook string, since time.Time) observe.Alert {
	if since.IsZero() || since.After(f.Now) {
		since = f.Now
	}
	return observe.Alert{
		ID:       id,
		Severity: severity,
		Title:    title,
		Detail:   detail,
		Source:   AlertSourceResource,
		Since:    since.UTC().Format(time.RFC3339),
		Until:    f.Now.UTC().Add(alertUntil).Format(time.RFC3339),
		Link:     link,
		Runbook:  runbook,
	}
}

// alertProvisioningStuck: FAILED or PARTIAL jobs that nobody has touched for
// ProvisioningStuck. A failed job never recovers on its own, so waiting is the
// problem.
func alertProvisioningStuck(f resourceFacts, th AlertThresholds) []observe.Alert {
	j := f.StuckJobs
	if j == nil || j.Count <= 0 {
		return nil
	}
	parts := []string{}
	if n := j.ByStatus[catalog.JobFailed]; n > 0 {
		parts = append(parts, fmt.Sprintf("失败 %d", n))
	}
	if n := j.ByStatus[catalog.JobPartial]; n > 0 {
		parts = append(parts, fmt.Sprintf("部分成功 %d", n))
	}
	detail := fmt.Sprintf("%d 个开通任务（%s）超过 %s没有处理", j.Count, strings.Join(parts, "、"), humanDuration(th.ProvisioningStuck))
	if !j.Oldest.IsZero() {
		detail += fmt.Sprintf("，最久已等待 %s", humanDuration(f.Now.Sub(j.Oldest)))
	}
	return []observe.Alert{newResourceAlert(f, "provisioning:stuck", "red", "开通任务失败后无人处理", detail,
		"/provisioning", "打开开通页查看失败原因，修复后重试；无法恢复时释放已占资源并通知客户。", j.Oldest)}
}

// alertGPUPools: an active pool whose used cards reach CapacityPct of its
// capacity. Red when it is completely full, because the next order cannot be
// delivered. Pools in maintenance, or with no capacity set, are ignored.
func alertGPUPools(f resourceFacts, th AlertThresholds) []observe.Alert {
	if !f.HavePools {
		return nil
	}
	var out []observe.Alert
	for _, p := range f.Pools {
		if p.Status != store.PoolActive || p.Capacity <= 0 {
			continue
		}
		if p.Used*100 < p.Capacity*th.CapacityPct {
			continue
		}
		severity := "yellow"
		if p.Used >= p.Capacity {
			severity = "red"
		}
		pct := p.Used * 100 / p.Capacity
		out = append(out, newResourceAlert(f, fmt.Sprintf("gpu:pool:%d", p.ID), severity,
			fmt.Sprintf("GPU 池「%s」占用 %d%%", p.Name, pct),
			fmt.Sprintf("已用 %d / %d 卡（集群 %s，型号 %s），阈值 %d%%", p.Used, p.Capacity, dash(p.ClusterRef), dash(p.GPUType), th.CapacityPct),
			"/compute/pools", "在库存页确认是否有故障卡，需要时扩容或把负载迁到其他池。", time.Time{}))
	}
	return out
}

// alertInventoryStale: reported data older than InventoryStale, grouped by
// cluster. Such rows no longer take part in allocation (see inventory.Fresh),
// and the usual cause is a collector that stopped or lost its route to the
// platform. A cluster that never reported has no rows and therefore no alert.
func alertInventoryStale(f resourceFacts, th AlertThresholds) []observe.Alert {
	inv := f.Inventory
	if inv == nil {
		return nil
	}
	limit := int(th.InventoryStale / time.Second)
	stale := func(age int) bool { return age < 0 || age > limit }

	type tally struct {
		gpu, storage, network int
		maxAge                int
		lastSeen              time.Time // newest observation among the stale rows
	}
	by := map[string]*tally{}
	touch := func(cluster string, age int, observed time.Time, bump func(*tally)) {
		if !stale(age) {
			return
		}
		t := by[cluster]
		if t == nil {
			t = &tally{}
			by[cluster] = t
		}
		bump(t)
		if age > t.maxAge {
			t.maxAge = age
		}
		if observed.After(t.lastSeen) {
			t.lastSeen = observed
		}
	}
	for _, g := range inv.GPU.Groups {
		touch(g.ClusterRef, g.AgeSec, g.ObservedAt, func(t *tally) { t.gpu++ })
	}
	for _, s := range inv.Storage {
		touch(s.ClusterRef, s.AgeSec, s.ObservedAt, func(t *tally) { t.storage++ })
	}
	for _, n := range inv.Network {
		touch(n.ClusterRef, n.AgeSec, n.ObservedAt, func(t *tally) { t.network++ })
	}
	clusters := make([]string, 0, len(by))
	for c := range by {
		clusters = append(clusters, c)
	}
	sort.Strings(clusters)

	var out []observe.Alert
	for _, c := range clusters {
		t := by[c]
		parts := []string{}
		if t.gpu > 0 {
			parts = append(parts, fmt.Sprintf("GPU %d 组", t.gpu))
		}
		if t.storage > 0 {
			parts = append(parts, fmt.Sprintf("存储 %d 项", t.storage))
		}
		if t.network > 0 {
			parts = append(parts, fmt.Sprintf("网络 %d 项", t.network))
		}
		age := "从未上报"
		if !t.lastSeen.IsZero() {
			age = fmt.Sprintf("最久已 %s", humanDuration(time.Duration(t.maxAge)*time.Second))
		}
		out = append(out, newResourceAlert(f, "inventory:stale:"+c, "yellow",
			fmt.Sprintf("集群 %s 库存上报过期", dash(c)),
			fmt.Sprintf("%s超过 %s没有更新（%s）。这些数据已不参与分配，采集器可能掉线。", strings.Join(parts, "、"), humanDuration(th.InventoryStale), age),
			"/compute/inventory", "检查该集群的库存采集器是否在运行、能否连到平台；恢复上报后告警自动消失。", t.lastSeen))
	}
	return out
}

// alertLowSellable: storage and network targets that are fresh and usable but
// whose sellable amount (free - holds - watermark) fell below LowSellablePct of
// the total. Stale or unreachable targets are left to alertInventoryStale: their
// sellable amount is forced to zero, which says nothing about stock. Red when
// something is already at zero.
func alertLowSellable(f resourceFacts, th AlertThresholds) []observe.Alert {
	inv := f.Inventory
	if inv == nil {
		return nil
	}
	type line struct {
		name     string
		sellable int
		total    int
	}
	collect := func(kind string) map[string][]line {
		by := map[string][]line{}
		switch kind {
		case "storage":
			for _, s := range inv.Storage {
				if s.State != inventory.StateOK || !lowShare(s.SellableGB, s.CapacityTotalGB, th.LowSellablePct) {
					continue
				}
				by[s.ClusterRef] = append(by[s.ClusterRef], line{joinNonEmpty("/", s.StorageClass, s.Protocol, s.NetworkID), s.SellableGB, s.CapacityTotalGB})
			}
		default:
			for _, n := range inv.Network {
				if n.State != inventory.StateOK || !lowShare(n.SellableMbps, n.BandwidthMbps, th.LowSellablePct) {
					continue
				}
				by[n.ClusterRef] = append(by[n.ClusterRef], line{joinNonEmpty("/", n.Fabric, n.NetworkID), n.SellableMbps, n.BandwidthMbps})
			}
		}
		return by
	}
	var out []observe.Alert
	for _, kind := range []string{"storage", "network"} {
		label, unit := "存储", "GB"
		if kind == "network" {
			label, unit = "网络", "Mbps"
		}
		by := collect(kind)
		clusters := make([]string, 0, len(by))
		for c := range by {
			clusters = append(clusters, c)
		}
		sort.Strings(clusters)
		for _, c := range clusters {
			lines := by[c]
			sort.SliceStable(lines, func(i, j int) bool { return lines[i].name < lines[j].name })
			severity := "yellow"
			shown := make([]string, 0, 3)
			for i, l := range lines {
				if l.sellable <= 0 {
					severity = "red"
				}
				if i < 3 {
					shown = append(shown, fmt.Sprintf("%s 可售 %d / %d %s", dash(l.name), l.sellable, l.total, unit))
				}
			}
			detail := strings.Join(shown, "；")
			if len(lines) > len(shown) {
				detail += fmt.Sprintf("；共 %d 项", len(lines))
			}
			detail += fmt.Sprintf("。阈值：可售量低于总量的 %d%%", th.LowSellablePct)
			out = append(out, newResourceAlert(f, fmt.Sprintf("inventory:low:%s:%s", kind, c), severity,
				fmt.Sprintf("集群 %s %s可售量不足", dash(c), label), detail,
				"/compute/inventory", "确认客户用量是否异常，需要时扩容该目标或把新订单引向其他集群。", time.Time{}))
		}
	}
	return out
}

// lowShare reports sellable < pct% of total. A target with no capacity at all
// is not "running low", it is not provisioned, so it never matches.
func lowShare(sellable, total, pct int) bool {
	if total <= 0 {
		return false
	}
	return sellable*100 < total*pct
}

// alertPriceMissing: SKUs that are on sale (subscription billing) without a
// price in force. The listing gate refuses to put such a SKU on sale, so one
// appears here only when its price later expired or was retired.
func alertPriceMissing(f resourceFacts, th AlertThresholds) []observe.Alert {
	if !f.HavePriceless || len(f.Priceless) == 0 {
		return nil
	}
	names := make([]string, 0, 3)
	for i, p := range f.Priceless {
		if i >= 3 {
			break
		}
		label := p.SKUCode
		if p.Name != "" {
			label = p.Name + "（" + p.SKUCode + "）"
		}
		names = append(names, label+" "+catalog.PriceStatusLabel(p.PriceStatus))
	}
	detail := fmt.Sprintf("%d 个在售包月商品没有生效中的价格：%s", len(f.Priceless), strings.Join(names, "；"))
	if len(f.Priceless) > len(names) {
		detail += "…"
	}
	return []observe.Alert{newResourceAlert(f, "catalog:price-missing", "red", "在售商品缺少价格", detail,
		"/catalog?pricing="+f.Priceless[0].SKUCode, "在商品的「定价」里发布价格，或先把商品下架。", time.Time{})}
}

// alertComputeOffline: the control plane has a compute address but the service
// does not answer its health check, so GPU instances cannot be allocated or
// released. Not configured is not an outage and raises nothing.
func alertComputeOffline(f resourceFacts, th AlertThresholds) []observe.Alert {
	if !f.ComputeConfigured || !f.ComputeChecked || f.ComputeOnline {
		return nil
	}
	return []observe.Alert{newResourceAlert(f, "compute:offline", "red", "算力服务不在线",
		"控制面连不上算力服务（计算池 node_ready=false），GPU 实例无法分配和释放。",
		"/compute/pools", "检查 compute 进程是否在运行、COMPUTE_URL 是否正确；恢复后告警自动消失。", time.Time{})}
}

// alertKYCBacklog: KYC applications waiting longer than KYCBacklog.
func alertKYCBacklog(f resourceFacts, th AlertThresholds) []observe.Alert {
	k := f.KYC
	if k == nil || k.Overdue <= 0 {
		return nil
	}
	detail := fmt.Sprintf("%d 份实名认证超过 %s没有审核（待审共 %d 份）", k.Overdue, humanDuration(th.KYCBacklog), k.Open)
	if !k.Oldest.IsZero() {
		detail += fmt.Sprintf("，最久已等待 %s", humanDuration(f.Now.Sub(k.Oldest)))
	}
	return []observe.Alert{newResourceAlert(f, "kyc:backlog", "yellow", "实名认证审核积压", detail,
		"/kyc-review", "打开实名审核逐个通过或驳回；驳回要写明原因，客户会看到。", k.Oldest)}
}

// resourceTodos are the counts an operator can act on right now. They carry no
// threshold: any waiting item is work.
func resourceTodos(f resourceFacts) []Todo {
	var out []Todo
	if f.JobStats != nil {
		n := f.JobStats.ByStatus[catalog.JobFailed] + f.JobStats.ByStatus[catalog.JobRolledBack] + f.JobStats.ByStatus[catalog.JobPartial]
		if n > 0 {
			out = append(out, Todo{ID: "todo:provisioning", Text: fmt.Sprintf("%d 个开通任务失败或需要处理", n), Link: "/provisioning", Severity: "red"})
		}
	}
	if f.KYC != nil && f.KYC.Open > 0 {
		out = append(out, Todo{ID: "todo:kyc", Text: fmt.Sprintf("%d 份实名认证待审核", f.KYC.Open), Link: "/kyc-review", Severity: "yellow"})
	}
	return out
}

// gatherResourceFacts reads every source in parallel under one deadline. It
// never returns an error: a source that fails is logged and left unset.
func (s *Server) gatherResourceFacts(ctx context.Context) resourceFacts {
	f := resourceFacts{Now: s.now()}
	th := s.alertThresholds()
	var wg sync.WaitGroup
	run := func(name string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				log.Printf("resource alerts: %s unavailable: %v", name, err)
			}
		}()
	}

	if s.Catalog != nil && s.Catalog.Store != nil && s.Catalog.Store.DB != nil {
		cs := s.Catalog.Store
		run("provisioning", func() error {
			j, err := cs.StuckJobs(ctx, []string{catalog.JobFailed, catalog.JobPartial}, f.Now.Add(-th.ProvisioningStuck))
			if err == nil {
				f.StuckJobs = &j
			}
			return err
		})
		run("provisioning stats", func() error {
			st, err := cs.JobStats(ctx, 0)
			if err == nil {
				f.JobStats = &st
			}
			return err
		})
		run("price", func() error {
			list, err := s.Catalog.PricelessOnSale(ctx)
			if err == nil {
				f.Priceless, f.HavePriceless = list, true
			}
			return err
		})
	}
	if s.Store != nil && s.Store.DB != nil {
		run("gpu pools", func() error {
			pools, err := s.Store.ListComputePools()
			if err == nil {
				f.Pools, f.HavePools = pools, true
			}
			return err
		})
		run("kyc", func() error {
			k, err := s.Store.KYCBacklog(f.Now.Add(-th.KYCBacklog))
			if err == nil {
				f.KYC = &k
			}
			return err
		})
		if book := s.inventoryBook(); book != nil {
			run("inventory", func() error {
				sum, err := book.Summary(ctx)
				if err == nil {
					f.Inventory = &sum
				}
				return err
			})
		}
	}
	if s.Compute != nil && s.Compute.Base != "" {
		f.ComputeConfigured = true
		run("compute", func() error {
			ok, err := s.Compute.Health(ctx)
			f.ComputeChecked, f.ComputeOnline = true, err == nil && ok
			return nil // an unreachable service is the finding, not a failure to look
		})
	}
	wg.Wait()
	return f
}

// resourceAlertCache holds the last evaluated view for alertCacheTTL.
type resourceAlertCache struct {
	mu   sync.Mutex
	at   time.Time
	view resourceView
	ok   bool
}

// resourceSnapshot returns the resource alerts and todos, recomputed at most once
// per alertCacheTTL no matter how many callers ask. The gathering round runs on
// its own deadline, not the caller's, so a caller that gives up early cannot
// leave a half-read result in the cache.
func (s *Server) resourceSnapshot() resourceView {
	c := &s.resourceCache
	c.mu.Lock()
	defer c.mu.Unlock()
	now := s.now()
	if c.ok && now.Sub(c.at) < alertCacheTTL && !now.Before(c.at) {
		return c.view
	}
	ctx, cancel := context.WithTimeout(context.Background(), alertGatherTimeout)
	defer cancel()
	gather := s.gatherResourceFacts
	if s.resourceGather != nil {
		gather = s.resourceGather
	}
	c.view = buildResourceView(gather(ctx), s.alertThresholds())
	c.at, c.ok = now, true
	return c.view
}

// humanDuration renders a wait for people: "5 分钟", "2 小时 10 分钟", "3 天".
func humanDuration(d time.Duration) string {
	m := int(d / time.Minute)
	switch {
	case m < 1:
		return "不到 1 分钟"
	case m < 60:
		return fmt.Sprintf("%d 分钟", m)
	case m < 48*60:
		if m%60 == 0 {
			return fmt.Sprintf("%d 小时", m/60)
		}
		return fmt.Sprintf("%d 小时 %d 分钟", m/60, m%60)
	default:
		return fmt.Sprintf("%d 天", m/(24*60))
	}
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func joinNonEmpty(sep string, parts ...string) string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}
