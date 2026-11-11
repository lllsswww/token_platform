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

	metrics := s.Observe.ListMetrics(ctx)
	var reqs, errs, r429, redisFail int64
	var qps, errRate float64
	var p99 int64
	instances := make([]observe.Snapshot, 0, len(metrics))
	for _, m := range metrics {
		instances = append(instances, m)
		reqs += m.Requests
		errs += m.Errors
		r429 += m.Status429
		redisFail += m.RedisFail
		qps += m.QPS
		if m.P99MS > p99 {
			p99 = m.P99MS
		}
	}
	if reqs > 0 {
		errRate = float64(errs) / float64(reqs)
	}

	openBreakers := 0
	if s.Routing != nil {
		chs, err := s.Store.ListChannels()
		if err == nil {
			for _, ch := range chs {
				br := s.Routing.BreakerOf(ctx, ch.ID)
				if br.State == routing.BreakerOpen {
					openBreakers++
				}
			}
		}
	}
	mismatched, _ := s.Store.CountMismatchedBills()
	gpuUsed, gpuCap, _ := s.Store.GPUUtilization()
	gpuPct := 0.0
	if gpuCap > 0 {
		gpuPct = float64(gpuUsed) / float64(gpuCap)
	}
	alerts := []observe.Alert{}
	if s.Alerts != nil {
		alerts = s.Alerts.List(ctx)
	}

	return gin.H{
		"error_rate":     errRate,
		"p99_ms":         p99,
		"qps":            qps,
		"lag":            lag.Lag,
		"kafka_ok":       lag.Available,
		"kafka_error":    lag.Error,
		"recon_mismatch": mismatched,
		"open_breakers":  openBreakers,
		"status_429":     r429,
		"redis_fail":     redisFail,
		"gpu_used":       gpuUsed,
		"gpu_capacity":   gpuCap,
		"gpu_util":       gpuPct,
		"mysql_ok":       mysqlOK,
		"redis_ok":       redisOK,
		"fail_policy":    s.FailPolicy,
		"instances":      instances,
		"firing":         len(alerts),
		"snapshot":       s.Observe.Current(ctx),
		"requests":       reqs,
	}
}

func (s *Server) getTrace(c *gin.Context) {
	rid := strings.TrimSpace(c.Param("request_id"))
	if rid == "" {
		fail(c, http.StatusBadRequest, "request_id is required")
		return
	}
	spans := []observe.Span{}
	if s.Tracer != nil {
		spans = s.Tracer.Get(c.Request.Context(), rid)
	}
	var usageRow any
	if row, err := s.Store.GetUsageEvent(rid); err == nil {
		if s.denyIfOutsideScope(c, row.TenantID) {
			return
		}
		usageRow = toUsageDTO(row)
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	var ledger any
	if cli := s.billingClient(); cli != nil {
		q := url.Values{}
		q.Set("request_id", rid)
		q.Set("page_size", "20")
		var out gin.H
		if err := cli.Get(c.Request.Context(), "/internal/v1/ledger", q, &out); err == nil {
			ledger = out["items"]
		}
	}
	if len(spans) == 0 && usageRow == nil {
		fail(c, http.StatusNotFound, "trace not found")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"request_id": rid,
		"spans":      spans,
		"usage":      usageRow,
		"ledger":     ledger,
	})
}

func (s *Server) listAlerts(c *gin.Context) {
	seen := map[string]observe.Alert{}
	for _, a := range s.liveAlerts(c.Request.Context()) {
		seen[a.ID] = a
	}
	if s.Alerts != nil {
		for _, a := range s.Alerts.List(c.Request.Context()) {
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
		return items[i].Since > items[j].Since
	})
	c.JSON(http.StatusOK, gin.H{"items": items, "total": len(items)})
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
	c.JSON(http.StatusOK, gin.H{"items": out, "total": total, "page": q.Page, "page_size": q.PageSize})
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
	s.Alerts.ReplaceOwned(ctx, "controlplane", s.liveAlerts(ctx))
}

func (s *Server) liveAlerts(ctx context.Context) []observe.Alert {
	h := s.healthSnapshot(ctx)
	items := make([]observe.Alert, 0, 8)
	until := time.Now().UTC().Add(2 * time.Minute).Format(time.RFC3339)
	since := time.Now().UTC().Format(time.RFC3339)
	if ok, _ := h["mysql_ok"].(bool); !ok {
		items = append(items, observe.Alert{ID: "mysql:down", Severity: "red", Title: "MySQL 不可用", Detail: "控制面读库失败", Source: "controlplane", Since: since, Until: until})
	}
	if ok, _ := h["redis_ok"].(bool); !ok {
		items = append(items, observe.Alert{ID: "redis:down", Severity: "red", Title: "Redis 不可用", Detail: "限流策略 " + s.FailPolicy, Source: "controlplane", Since: since, Until: until})
	}
	kafkaOK, _ := h["kafka_ok"].(bool)
	if !kafkaOK {
		detail, _ := h["kafka_error"].(string)
		if detail == "" {
			detail = "用量管道连不上，转发仍可用"
		}
		items = append(items, observe.Alert{ID: "kafka:down", Severity: "yellow", Title: "Kafka 不可用", Detail: detail, Source: "controlplane", Since: since, Until: until})
	}
	lag, _ := h["lag"].(int64)
	threshold := s.KafkaLagAlert
	if threshold <= 0 {
		threshold = 200
	}
	if kafkaOK && lag >= threshold {
		items = append(items, observe.Alert{
			ID: "kafka:lag", Severity: "yellow", Title: "Kafka 积压",
			Detail: "lag=" + strconv.FormatInt(lag, 10), Source: "controlplane", Since: since, Until: until,
		})
	}
	if n, _ := h["recon_mismatch"].(int); n > 0 {
		items = append(items, observe.Alert{
			ID: "recon:mismatched", Severity: "red", Title: "对账失败",
			Detail: strconv.Itoa(n) + " 张账单 mismatched", Source: "controlplane", Since: since, Until: until,
		})
	}
	if n, _ := h["open_breakers"].(int); n > 0 {
		items = append(items, observe.Alert{
			ID: "breaker:open", Severity: "red", Title: "渠道熔断",
			Detail: strconv.Itoa(n) + " 条渠道处于 open", Source: "controlplane", Since: since, Until: until,
		})
	}
	if n, _ := h["redis_fail"].(int64); n > 0 {
		items = append(items, observe.Alert{
			ID: "redis:fail_policy", Severity: "yellow", Title: "Redis 故障降级已触发",
			Detail: "网关 fail_policy=" + s.FailPolicy, Source: "controlplane", Since: since, Until: until,
		})
	}
	return items
}
