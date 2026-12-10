package controlplane

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"token_system/internal/auth"
	"token_system/internal/observe"
	"token_system/internal/routing"
	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

func (s *Server) getHealth(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	out := s.healthSnapshot(ctx)
	out["firing"] = len(s.liveAlerts(ctx))
	c.JSON(http.StatusOK, out)
}

func (s *Server) healthSnapshot(ctx context.Context) gin.H {
	mysqlOK := s.Store != nil && s.Store.DB.PingContext(ctx) == nil
	redisOK := false
	if s.Redis != nil {
		redisOK = s.Redis.Ping(ctx).Err() == nil
	}
	topic := s.KafkaTopic
	if topic == "" {
		topic = usage.TopicUsageEvent
	}
	group := s.KafkaGroup
	if group == "" {
		group = usage.GroupMetering
	}
	lag := usage.FetchGroupLag(ctx, s.KafkaBrokers, topic, group)

	metrics, metricsErr := s.Observe.ListMetrics(ctx)
	roll := rollupGatewayMetrics(metrics, metricsErr == nil)

	openBreakers := 0
	breakersOK := true
	if s.Routing != nil {
		breakersOK = false
		if s.Store != nil {
			chs, err := s.Store.ListChannels()
			if err == nil {
				breakersOK = true
				for _, ch := range chs {
					br := s.Routing.BreakerOf(ctx, ch.ID)
					if br.State == routing.BreakerOpen {
						openBreakers++
					}
				}
			}
		}
	}
	reconOK := false
	mismatched := 0
	gpuOK := false
	gpuUsed, gpuCap := 0, 0
	if mysqlOK && s.Store != nil {
		if n, err := s.Store.CountMismatchedBills(); err == nil {
			reconOK = true
			mismatched = n
		}
		if used, cap, err := s.Store.GPUUtilization(); err == nil {
			gpuOK = true
			gpuUsed, gpuCap = used, cap
		}
	}
	gpuPct := 0.0
	if gpuCap > 0 {
		gpuPct = float64(gpuUsed) / float64(gpuCap)
	}
	alerts := []observe.Alert{}
	if s.Alerts != nil {
		alerts = s.Alerts.List(ctx)
	}

	return gin.H{
		"error_rate":         roll.ErrorRate,
		"p99_ms":             roll.P99,
		"qps":                roll.QPS,
		"lag":                lag.Lag,
		"kafka_ok":           lag.Available,
		"kafka_configured":   len(s.KafkaBrokers) > 0,
		"kafka_error":        lag.Error,
		"recon_mismatch":     mismatched,
		"recon_ok":           reconOK,
		"open_breakers":      openBreakers,
		"breakers_ok":        breakersOK,
		"status_429":         roll.Status429,
		"redis_fail":         roll.RedisFail,
		"gpu_used":           gpuUsed,
		"gpu_capacity":       gpuCap,
		"gpu_util":           gpuPct,
		"gpu_ok":             gpuOK,
		"capacity_alert_pct": s.alertThresholds().CapacityPct,
		"mysql_ok":           mysqlOK,
		"redis_ok":           redisOK,
		"fail_policy":        s.FailPolicy,
		"metrics_ok":         roll.MetricsOK,
		"window_ok":          roll.WindowOK,
		"window_idle":        roll.WindowIdle,
		"rate_window_sec":    roll.RateWindowSec,
		"instances":          roll.Instances,
		"firing":             len(alerts),
		"snapshot":           s.Observe.Current(ctx),
		"requests":           roll.Requests,
	}
}

func (s *Server) getTrace(c *gin.Context) {
	rid := strings.TrimSpace(c.Param("request_id"))
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	spans := []observe.Span{}
	steps := []observe.Step{}
	if s.Tracer != nil {
		spans = s.Tracer.Get(c.Request.Context(), rid)
		steps = s.Tracer.GetSteps(c.Request.Context(), rid)
	}
	var usageRow any
	usageTenant := int64(0)
	hasUsage := false
	if row, err := s.Store.GetUsageEvent(rid); err == nil {
		if s.denyIfOutsideScope(c, row.TenantID) {
			return
		}
		usageRow = toUsageDTO(row)
		usageTenant = row.TenantID
		hasUsage = true
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	scopeID, scoped := s.scopeTenantID(c)
	spans, steps = applyTenantTraceScope(scoped, scopeID, hasUsage, spans, steps)
	var ledger any
	if !scoped || hasUsage {
		tenantFilter := int64(0)
		if scoped {
			tenantFilter = scopeID
		}
		ledger = s.traceLedger(c, rid, tenantFilter)
	}
	if len(spans) == 0 && usageRow == nil && len(steps) == 0 {
		fail(c, http.StatusNotFound, "trace not found")
		return
	}
	scores, err := s.visibleScores(c, rid, usageTenant)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"request_id": rid,
		"spans":      spans,
		"steps":      steps,
		"usage":      usageRow,
		"ledger":     ledger,
		"scores":     latestScores(scores),
	})
}

// applyTenantTraceScope hides gate spans and, via the caller, the ledger when
// a tenant session has no usage row for this request. Spans do not carry a
// tenant id, so they are only shown once the usage row has proved ownership.
func applyTenantTraceScope(scoped bool, scopeID int64, hasUsage bool, spans []observe.Span, steps []observe.Step) ([]observe.Span, []observe.Step) {
	if !scoped {
		return spans, steps
	}
	if observe.StepTenant(steps) > 0 && observe.StepTenant(steps) != scopeID {
		steps = []observe.Step{}
	}
	if !hasUsage {
		spans = []observe.Span{}
	}
	if spans == nil {
		spans = []observe.Span{}
	}
	if steps == nil {
		steps = []observe.Step{}
	}
	return spans, steps
}

func (s *Server) traceLedger(c *gin.Context, rid string, tenantID int64) any {
	cli := s.billingClient()
	if cli == nil {
		return nil
	}
	q := url.Values{}
	q.Set("request_id", rid)
	q.Set("page_size", "20")
	if tenantID > 0 {
		q.Set("tenant_id", strconv.FormatInt(tenantID, 10))
	}
	var out gin.H
	if err := cli.Get(c.Request.Context(), "/internal/v1/ledger", q, &out); err != nil {
		return nil
	}
	if tenantID > 0 {
		return filterLedgerTenant(out["items"], tenantID)
	}
	return out["items"]
}

func filterLedgerTenant(raw any, tenantID int64) any {
	items, ok := raw.([]any)
	if !ok {
		return []any{}
	}
	kept := make([]any, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		if ledgerTenantID(m["tenant_id"]) == tenantID {
			kept = append(kept, it)
		}
	}
	return kept
}

func ledgerTenantID(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case int:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i
	default:
		return 0
	}
}

// listAlerts returns what is firing now plus the dashboard todos:
//
//	{"items": [Alert...], "total": N, "todos": [Todo...]}
//
// Alerts owned by this process are taken from the live evaluation only: the
// copies evalAlerts keeps in Redis linger for a few seconds after a rule
// recovers, and showing them would make a fixed problem look alive. Alerts from
// other producers (gateway, commerce) come from Redis. Resource alerts and todos
// are platform-internal and are withheld from tenant-scoped sessions.
func (s *Server) listAlerts(c *gin.Context) {
	ctx := c.Request.Context()
	tenantSession := false
	if ident, ok := identityFrom(c); ok {
		_, tenantSession = ident.TenantScoped()
	}
	seen := map[string]observe.Alert{}
	for _, a := range s.liveAlerts(ctx) {
		if tenantSession && a.Source == AlertSourceResource {
			continue
		}
		seen[a.ID] = a
	}
	if s.Alerts != nil {
		for _, a := range s.Alerts.List(ctx) {
			if a.Source == AlertSourceControlplane || a.Source == AlertSourceResource {
				continue
			}
			if _, ok := seen[a.ID]; !ok {
				seen[a.ID] = a
			}
		}
	}
	items := make([]observe.Alert, 0, len(seen))
	for _, a := range seen {
		items = append(items, a)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Severity != items[j].Severity {
			return items[i].Severity == "red"
		}
		if items[i].Since != items[j].Since {
			return items[i].Since > items[j].Since
		}
		return items[i].ID < items[j].ID
	})
	items = s.decorateAlertsFromDB(ctx, items)
	todos := []Todo{}
	if !tenantSession {
		todos = append(todos, s.resourceSnapshot().Todos...)
	}
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items), "todos": todos})
}

func (s *Server) listAudit(c *gin.Context) {
	q := store.AuditQuery{
		Action:   strings.TrimSpace(c.Query("action")),
		Page:     intQuery(c, "page", 1),
		PageSize: intQuery(c, "page_size", 20),
	}
	if raw := strings.TrimSpace(c.Query("actor_user_id")); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			fail(c, http.StatusBadRequest, "invalid actor_user_id")
			return
		}
		q.ActorUserID = id
	}
	var ok bool
	if q.From, q.To, ok = parseCreatedRange(c); !ok {
		return
	}
	items, total, err := s.Store.ListAudit(q)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]gin.H, 0, len(items))
	for _, row := range items {
		item := gin.H{
			"id":            row.ID,
			"actor_user_id": row.ActorUserID,
			"actor_name":    row.ActorName,
			"action":        row.Action,
			"target_type":   row.TargetType,
			"target_id":     row.TargetID,
			"result":        row.Result,
			"ip":            row.IP,
			"request_id":    row.RequestID,
			"tenant_id":     row.TenantID,
			"reason":        row.Reason,
			"created_at":    row.CreatedAt.Format("2006-01-02 15:04:05"),
		}
		if row.BeforeJSON != "" {
			item["before"] = json.RawMessage(row.BeforeJSON)
		}
		if row.AfterJSON != "" {
			item["after"] = json.RawMessage(row.AfterJSON)
		}
		out = append(out, item)
	}
	c.JSON(http.StatusOK, gin.H{
		"items": out, "total": total, "page": q.Page, "page_size": q.PageSize,
		"actions": auditActionOptions(),
	})
}

func (s *Server) auditWrites() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		default:
			c.Next()
			return
		}
		c.Next()
		ident, ok := identityFrom(c)
		if !ok || ident.User.ID <= 0 || (s.Store == nil && s.auditHook == nil) {
			return
		}
		if c.GetBool(ctxAuditSkip) {
			return
		}
		action, targetType, targetID, skip := auditResolve(c)
		if skip || action == "" {
			return
		}
		result := "ok"
		if c.Writer.Status() >= 400 {
			result = "error"
		}
		row := store.AuditRow{
			ActorUserID: ident.User.ID,
			Action:      action,
			TargetType:  targetType,
			TargetID:    targetID,
			Result:      result,
			IP:          c.ClientIP(),
			RequestID:   requestID(c),
			TenantID:    auditTenantID(c, ident),
			Reason:      auditReason(c),
			BeforeJSON:  auditCtxString(c, ctxAuditBefore),
			AfterJSON:   auditCtxString(c, ctxAuditAfter),
		}
		if s.auditHook != nil {
			s.auditHook(row)
			return
		}
		if err := s.Store.AppendAudit(row); err != nil {
			log.Printf("admin_audit: %v", err)
		}
	}
}

// auditTenantID is the tenant an action touched: what the handler recorded,
// else the caller's own tenant, else the tenant named in the route or query.
func auditTenantID(c *gin.Context, ident auth.Identity) int64 {
	if v, ok := c.Get(ctxAuditTenant); ok {
		if id, ok := v.(int64); ok && id > 0 {
			return id
		}
	}
	if id, scoped := ident.TenantScoped(); scoped && id > 0 {
		return id
	}
	if strings.HasPrefix(c.FullPath(), "/api/v1/tenants/:id") {
		if id, err := strconv.ParseInt(c.Param("id"), 10, 64); err == nil && id > 0 {
			return id
		}
	}
	for _, raw := range []string{c.Param("tenant_id"), c.Query("tenant_id")} {
		if id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && id > 0 {
			return id
		}
	}
	return 0
}

func auditMeta(c *gin.Context) (action, targetType, targetID string) {
	path := c.FullPath()
	if path == "" {
		path = c.Request.URL.Path
	}
	id := strings.TrimSpace(c.Param("id"))
	if id == "" {
		id = strings.TrimSpace(c.Param("no"))
	}
	switch {
	case strings.Contains(path, "/members/invites") && strings.Contains(path, "/revoke"):
		return "member.invite.revoke", "invite", id
	case strings.Contains(path, "/me/invites/decline"):
		return "", "", ""
	case strings.Contains(path, "/me/invites") && strings.Contains(path, "/accept"):
		return "member.invite.accept", "invite", id
	case strings.Contains(path, "/members/invites"):
		return "member.invite.create", "invite", id
	case strings.Contains(path, "/members/sub-accounts") && c.Request.Method == http.MethodDelete:
		return "member.sub_account.delete", "user", id
	case strings.Contains(path, "/members/sub-accounts"):
		return "", "", ""
	case strings.Contains(path, "/me/enterprise-email"):
		uid := ""
		if ident, ok := identityFrom(c); ok {
			uid = strconv.FormatInt(ident.User.ID, 10)
		}
		return "member.email.bind", "user", uid
	case strings.Contains(path, "/channels"):
		return verbAction(c.Request.Method, "channel"), "channel", id
	case strings.Contains(path, "/routes"):
		return verbAction(c.Request.Method, "route"), "route", id
	case strings.Contains(path, "/tokens") && strings.Contains(path, "/revoke"):
		return "token.revoke", "token", id
	case strings.Contains(path, "/tokens") && strings.Contains(path, "/freeze"):
		return "token.freeze", "token", id
	case strings.Contains(path, "/tokens") && strings.Contains(path, "/unfreeze"):
		return "token.unfreeze", "token", id
	case strings.Contains(path, "/tokens") && strings.Contains(path, "/rotate"):
		return "token.rotate", "token", id
	case strings.Contains(path, "/token-blacklist"):
		return verbAction(c.Request.Method, "token.blacklist"), "token_blacklist", id
	case strings.Contains(path, "/ip-blacklist"):
		return verbAction(c.Request.Method, "ip.blacklist"), "ip_blacklist", id
	case strings.Contains(path, "/tokens") && strings.Contains(path, "/blacklist"):
		return "token.blacklist", "token", id
	case strings.Contains(path, "/tokens"):
		return verbAction(c.Request.Method, "token"), "token", id
	case strings.Contains(path, "/exchange-rates"):
		return verbAction(c.Request.Method, "exchange_rate"), "exchange_rate", id
	case strings.Contains(path, "/price-plans") && strings.Contains(path, "/publish"):
		return "price.publish", "price_plan", id
	case strings.Contains(path, "/price-plans") && strings.Contains(path, "/retire"):
		return "price.retire", "price_plan", id
	case strings.Contains(path, "/price-plans") && strings.Contains(path, "/restore"):
		return "price.restore", "price_plan", id
	case strings.Contains(path, "/price-plans"):
		return verbAction(c.Request.Method, "price"), "price_plan", id
	case strings.Contains(path, "/orders") && strings.Contains(path, "/refund"):
		return "payment.refund", "order", id
	case strings.Contains(path, "/orders") && strings.Contains(path, "/pay"):
		return "order.pay", "order", id
	case strings.Contains(path, "/orders") && strings.Contains(path, "/confirm"):
		return "payment.settle", "order", id
	case strings.Contains(path, "/orders") && strings.Contains(path, "/close"):
		return "order.close", "order", id
	case strings.Contains(path, "/bills") && strings.Contains(path, "/settle"):
		return "payment.settle", "bill", id
	case strings.Contains(path, "/payments") && strings.Contains(path, "/refund"):
		return "payment.refund", "payment", id
	case strings.Contains(path, "/payments") && strings.Contains(path, "/sync"):
		return "payment.settle", "payment", id
	case strings.Contains(path, "/payments") && strings.Contains(path, "/sandbox-pay"):
		return "payment.sandbox", "payment", id
	case strings.Contains(path, "/recharges") && strings.Contains(path, "/confirm"):
		return "payment.settle", "recharge", id
	case strings.Contains(path, "/iam/roles") && strings.Contains(path, "/capabilities"):
		return "iam.capability.map", "role", id
	case strings.Contains(path, "/iam/"):
		return verbAction(c.Request.Method, "iam"), "iam", id
	case strings.Contains(path, "/rate-limits"):
		return verbAction(c.Request.Method, "ratelimit"), "rate_limit", id
	case strings.Contains(path, "/quotas"):
		return verbAction(c.Request.Method, "quota"), "quota", id
	case strings.Contains(path, "/spend-budgets"):
		return verbAction(c.Request.Method, "budget"), "spend_budget", id
	case strings.Contains(path, "/validate-policies"):
		return verbAction(c.Request.Method, "validate"), "validate_policy", id
	case strings.Contains(path, "/safety/"):
		return verbAction(c.Request.Method, "safety"), "safety", id
	case strings.Contains(path, "/resources") && strings.Contains(path, "/release"):
		return "provisioning.release", "resource_instance", id
	case strings.Contains(path, "/provisioning") && strings.Contains(path, "/release"):
		return "provisioning.release", "provisioning_job", id
	case strings.Contains(path, "/skus"):
		return verbAction(c.Request.Method, "sku"), "resource_sku", id
	case strings.Contains(path, "/tenants"):
		return verbAction(c.Request.Method, "tenant"), "tenant", id
	default:
		return verbAction(c.Request.Method, strings.Trim(path, "/")), "config", id
	}
}

func verbAction(method, resource string) string {
	switch method {
	case http.MethodPost:
		return resource + ".create"
	case http.MethodPut, http.MethodPatch:
		return resource + ".update"
	case http.MethodDelete:
		return resource + ".delete"
	default:
		return resource + ".write"
	}
}

func (s *Server) RunObserve(ctx context.Context) {
	s.evalAlerts(ctx)
	s.publishSnapshot(ctx)
	s.scanTokenLifecycle()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	snap := time.NewTicker(2 * time.Second)
	defer snap.Stop()
	life := time.NewTicker(30 * time.Second)
	defer life.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.evalAlerts(ctx)
		case <-snap.C:
			s.publishSnapshot(ctx)
		case <-life.C:
			s.scanTokenLifecycle()
		}
	}
}

func (s *Server) scanTokenLifecycle() {
	if s.Store == nil {
		return
	}
	now := time.Now()
	expired, err := s.Store.ExpireDueTokens(now)
	if err != nil {
		log.Printf("token expire scan: %v", err)
	} else if len(expired) > 0 {
		s.Tokens.DropMany(context.Background(), expired)
	}
	rotated, err := s.Store.FinishRotateGrace(now)
	if err != nil {
		log.Printf("token rotate scan: %v", err)
	} else if len(rotated) > 0 {
		s.Tokens.DropMany(context.Background(), rotated)
		for _, h := range rotated {
			_ = s.Tokens.Invalidate(context.Background(), h)
		}
	}
}

func (s *Server) publishSnapshot(ctx context.Context) {
	ver, err := s.Store.SnapshotVersion()
	if err != nil || ver == "" {
		return
	}
	if cur := s.Observe.Current(ctx); cur == ver {
		return
	}
	s.Observe.Publish(ctx, ver)
}

func (s *Server) evalAlerts(ctx context.Context) {
	if s.Alerts == nil {
		return
	}
	// One owner per source: ReplaceOwned drops what an owner no longer raises, so
	// both owners are always replaced, even when one of them has nothing now.
	// State is recorded on the same pass: a repeat of the same id updates one
	// row, and a silenced id is not paged.
	firing := s.syncAlertState(ctx, s.liveAlerts(ctx))
	owned := map[string][]observe.Alert{AlertSourceControlplane: {}, AlertSourceResource: {}}
	for _, a := range firing {
		owned[a.Source] = append(owned[a.Source], a)
	}
	for owner, items := range owned {
		s.Alerts.ReplaceOwned(ctx, owner, items)
	}
}

// liveAlerts is every alert the control plane raises right now: its own
// dependencies (source "controlplane") plus the resource rules (source
// "resource", cached for at most alertCacheTTL, see alert_rules.go).
func (s *Server) liveAlerts(ctx context.Context) []observe.Alert {
	items := s.platformAlerts(ctx)
	return append(items, s.resourceSnapshot().Alerts...)
}

// platformAlerts are the checks on the platform's own dependencies. The Kafka
// "not configured" case is not an alert: running without a usage pipeline is a
// deployment choice, and the health page already says "未配置".
func (s *Server) platformAlerts(ctx context.Context) []observe.Alert {
	h := s.healthSnapshot(ctx)
	items := make([]observe.Alert, 0, 8)
	until := time.Now().UTC().Add(alertUntil).Format(time.RFC3339)
	since := time.Now().UTC().Format(time.RFC3339)
	add := func(id, severity, title, detail, link, runbook string) {
		items = append(items, observe.Alert{
			ID: id, Severity: severity, Title: title, Detail: detail, Source: AlertSourceControlplane,
			Since: since, Until: until, Link: link, Runbook: runbook,
		})
	}
	if ok, _ := h["mysql_ok"].(bool); !ok {
		add("mysql:down", "red", "MySQL 不可用", "控制面读库失败", "/health",
			"检查 MySQL 进程、连接数和磁盘；期间多数页面不可用，先恢复数据库。")
	}
	if ok, _ := h["redis_ok"].(bool); !ok {
		add("redis:down", "red", "Redis 不可用", "限流策略 "+s.FailPolicy, "/health",
			"检查 Redis 进程和网络；期间限流按 fail_policy 降级，会话可能丢失。")
	}
	kafkaOK, _ := h["kafka_ok"].(bool)
	kafkaConfigured, _ := h["kafka_configured"].(bool)
	if !kafkaOK && kafkaConfigured {
		detail, _ := h["kafka_error"].(string)
		if detail == "" {
			detail = "用量管道连不上，转发仍可用"
		}
		add("kafka:down", "yellow", "Kafka 不可用", detail, "/pipeline",
			"检查 Kafka broker 地址和消费组；转发不受影响，但计量会延迟。")
	}
	lag, _ := h["lag"].(int64)
	threshold := s.KafkaLagAlert
	if threshold <= 0 {
		threshold = 200
	}
	if kafkaOK && lag >= threshold {
		add("kafka:lag", "yellow", "Kafka 积压", "lag="+strconv.FormatInt(lag, 10)+"，阈值 "+strconv.FormatInt(threshold, 10), "/pipeline",
			"查看计量消费者是否卡住；积压会让账单滞后。阈值由 KAFKA_LAG_ALERT 配置。")
	}
	if n, _ := h["recon_mismatch"].(int); n > 0 {
		add("recon:mismatched", "red", "对账失败", strconv.Itoa(n)+" 张账单 mismatched", "/recon-tickets",
			"对账只告警不改账；到对账工单核对差异后再处理。")
	}
	if n, _ := h["open_breakers"].(int); n > 0 {
		add("breaker:open", "red", "渠道熔断", strconv.Itoa(n)+" 条渠道处于 open", "/routing",
			"到路由观察查看是哪条渠道，确认上游可用后等待自动恢复，或切换渠道。")
	}
	windowOK, _ := h["window_ok"].(bool)
	redisFail, _ := h["redis_fail"].(int64)
	if redisFailFiring(windowOK, redisFail) {
		add("redis:fail_policy", "yellow", "Redis 故障降级已触发", "近 5 分钟网关 fail_policy="+s.FailPolicy, "/health",
			"检查 Redis；降级期间限流可能放宽或拒绝，按 fail_policy 而定。")
	}
	return items
}
