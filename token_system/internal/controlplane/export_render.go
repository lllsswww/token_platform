package controlplane

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"token_system/internal/catalog"
	"token_system/internal/store"
)

func (s *Server) renderExport(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	switch task.Kind {
	case exportAudit:
		return s.renderAuditCSV(ctx, task)
	case exportMetering:
		return s.renderMeteringCSV(ctx, task)
	case exportProvisioning:
		return s.renderProvisioningCSV(ctx, task)
	case exportResource:
		return s.renderResourceCSV(ctx, task)
	case exportRecon:
		return s.renderReconCSV(ctx, task)
	case exportTenant:
		return s.renderTenantCSV(ctx, task)
	default:
		return nil, 0, fmt.Errorf("unknown export kind %s", task.Kind)
	}
}

func exportWindow(filters map[string]string) (from, to time.Time, err error) {
	if from, err = exportBoundTime(filters["from"]); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if to, err = exportBoundTime(filters["to"]); err != nil {
		return time.Time{}, time.Time{}, err
	}
	return from, to, nil
}

func (s *Server) renderTenantCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	filters := decodeExportFilters(task.FiltersJSON)
	from, to, err := exportWindow(filters)
	if err != nil {
		return nil, 0, err
	}
	rows, err := collectExport(func(page, size int) ([]store.Tenant, int, error) {
		return s.Store.ListTenantsPage(store.PageQuery{
			Page: page, PageSize: size, Q: filters["q"], Sort: filters["sort"], Order: filters["order"],
			From: from, To: to, OmitClosed: filters["omit_closed"] == "1",
		}, task.ScopeTenantID)
	})
	if err != nil {
		return nil, 0, err
	}
	ids := make([]int64, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	facts, err := s.Store.TenantCustomerFacts(ids)
	if err != nil {
		return nil, 0, err
	}
	header := []string{"ID", "账号名", "类型", "实名", "开通", "主账号", "手机", "邮箱", "成员数", "状态", "宽限截止", "计费模式", "宽限天数", "失败调用", "出账周期", "计量窗口", "币种", "创建时间"}
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		fact := facts[row.ID]
		ownerName, ownerPhone, ownerEmail := "", "", ""
		if fact.Owner != nil {
			ownerName = fact.Owner.DisplayName
			if ownerName == "" {
				ownerName = fact.Owner.Name
			}
			ownerPhone = fact.Owner.Phone
			ownerEmail = fact.Owner.Email
		}
		graceDays := ""
		if row.GraceDays != nil {
			graceDays = strconv.Itoa(*row.GraceDays)
		}
		graceUntil := ""
		if row.GraceUntil != nil {
			graceUntil = formatExportTime(*row.GraceUntil)
		}
		out = append(out, []string{
			strconv.FormatInt(row.ID, 10),
			row.Name,
			tenantKindText(row.Kind),
			tenantKYCText(row.KYCStatus),
			tenantOpenedText(fact),
			ownerName,
			ownerPhone,
			ownerEmail,
			strconv.Itoa(fact.MemberCount),
			tenantStatusText(row.Status, row.StatusReason),
			graceUntil,
			billingModeText(row.BillingMode),
			graceDays,
			failChargeText(row.FailChargePolicy),
			billingCycleText(row.BillingCycle),
			meteringWindowText(row.MeteringWindow),
			row.SettlementCurrency,
			formatExportTime(row.CreatedAt),
		})
	}
	return csvFile(header, out), len(out), nil
}

func tenantKindText(kind string) string {
	if kind == store.TenantPersonal {
		return "个人"
	}
	return "企业"
}

func tenantKYCText(status string) string {
	switch status {
	case store.KYCVerified:
		return "已认证"
	case "rejected":
		return "已驳回"
	case "submitted", "reviewing":
		return "审核中"
	default:
		return "未认证"
	}
}

func tenantOpenedText(c store.TenantCustomer) string {
	if c.Opened {
		return "已开通"
	}
	if c.LoginReady {
		return "缺计费账户"
	}
	return "未开通登录"
}

func (s *Server) renderAuditCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	filters := decodeExportFilters(task.FiltersJSON)
	from, to, err := exportWindow(filters)
	if err != nil {
		return nil, 0, err
	}
	actorID, _ := strconv.ParseInt(filters["actor_user_id"], 10, 64)
	rows, err := collectExport(func(page, size int) ([]store.AuditRow, int, error) {
		return s.Store.ListAudit(store.AuditQuery{
			ActorUserID: actorID,
			Action:      filters["action"],
			Page:        page,
			PageSize:    size,
			From:        from,
			To:          to,
		})
	})
	if err != nil {
		return nil, 0, err
	}
	header := []string{"时间", "操作者", "动作", "对象类型", "对象", "结果", "原因", "IP", "请求编号"}
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		who := row.ActorName
		if who == "" {
			who = strconv.FormatInt(row.ActorUserID, 10)
		}
		out = append(out, []string{
			row.CreatedAt.Format("2006-01-02 15:04:05"),
			who,
			row.Action,
			row.TargetType,
			row.TargetID,
			row.Result,
			row.Reason,
			row.IP,
			row.RequestID,
		})
	}
	return csvFile(header, out), len(out), nil
}

func (s *Server) renderMeteringCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	filters := decodeExportFilters(task.FiltersJSON)
	from, to, err := exportWindow(filters)
	if err != nil {
		return nil, 0, err
	}
	tenantID, _ := strconv.ParseInt(filters["tenant_id"], 10, 64)
	channelID, _ := strconv.ParseInt(filters["channel_id"], 10, 64)
	rows, err := collectExport(func(page, size int) ([]store.UsageRecord, int, error) {
		items, total, err := s.Store.ListUsageRecords(store.UsageRecordQuery{
			TenantID:  tenantID,
			ChannelID: channelID,
			Model:     filters["model"],
			From:      from,
			To:        to,
			Page:      page,
			PageSize:  size,
		})
		return items, int(total), err
	})
	if err != nil {
		return nil, 0, err
	}
	header := []string{"窗口开始", "窗口结束", "租户", "模型", "渠道", "请求数", "tokens"}
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		channel := namedOrID(row.ChannelName, row.ChannelID, "未标注")
		out = append(out, []string{
			row.PeriodStart.UTC().Format(time.RFC3339),
			row.PeriodEnd.UTC().Format(time.RFC3339),
			namedOrID(row.TenantName, row.TenantID, ""),
			row.Model,
			channel,
			strconv.FormatInt(row.RequestCount, 10),
			strconv.FormatInt(row.TotalTokens, 10),
		})
	}
	return csvFile(header, out), len(out), nil
}

func (s *Server) renderProvisioningCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	if s.Catalog == nil || s.Catalog.Store == nil {
		return nil, 0, errCatalogMissing
	}
	filters := decodeExportFilters(task.FiltersJSON)
	from, to, err := exportWindow(filters)
	if err != nil {
		return nil, 0, err
	}
	tenantID, _ := strconv.ParseInt(filters["tenant_id"], 10, 64)
	rows, err := collectExport(func(page, size int) ([]catalog.Job, int, error) {
		return s.Catalog.Store.ListJobs(ctx, catalog.ListFilter{
			TenantID: tenantID,
			Status:   filters["status"],
			Query:    filters["q"],
			From:     from,
			To:       to,
			Page:     page,
			PageSize: size,
		})
	})
	if err != nil {
		return nil, 0, err
	}
	names := map[int64]string{}
	portal := task.ScopeTenantID > 0
	header := []string{"开通任务", "订单"}
	if !portal {
		header = append(header, "租户")
	}
	header = append(header, "状态", "商品", "耗时", "重试次数", "失败原因", "实例", "创建时间", "开始", "结束")
	out := make([][]string, 0, len(rows))
	for _, job := range rows {
		dto := job.ToDTO()
		if portal {
			dto = dto.ForTenant()
		}
		cells := []string{dto.ProvisioningID, dto.OrderID}
		if !portal {
			cells = append(cells, s.tenantLabel(dto.TenantID, names))
		}
		cells = append(cells,
			jobStatusText(dto.Status),
			skuSummary(dto.Plan, dto.Instances),
			exportDuration(job.StartedAt, job.FinishedAt, job.HasStarted, job.HasFinished),
			strconv.Itoa(dto.RetryCount),
			dto.RollbackReason,
			instanceCell(dto.Instances),
			formatExportInstant(dto.CreatedAt),
			dto.StartedAt,
			dto.FinishedAt,
		)
		out = append(out, cells)
	}
	return csvFile(header, out), len(out), nil
}

func (s *Server) renderResourceCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	if s.Catalog == nil || s.Catalog.Store == nil {
		return nil, 0, errCatalogMissing
	}
	filters := decodeExportFilters(task.FiltersJSON)
	from, to, err := exportWindow(filters)
	if err != nil {
		return nil, 0, err
	}
	tenantID, _ := strconv.ParseInt(filters["tenant_id"], 10, 64)
	rows, err := collectExport(func(page, size int) ([]catalog.Instance, int, error) {
		return s.Catalog.Store.ListInstances(ctx, catalog.ListFilter{
			TenantID:     tenantID,
			Status:       filters["status"],
			ResourceType: filters["resource_type"],
			SKUCode:      filters["sku_code"],
			Cluster:      filters["cluster"],
			Query:        filters["q"],
			From:         from,
			To:           to,
			Page:         page,
			PageSize:     size,
		})
	})
	if err != nil {
		return nil, 0, err
	}
	portal := task.ScopeTenantID > 0
	header := []string{"实例", "类型", "商品", "商品编码", "状态", "开通任务", "绑定", "创建时间"}
	out := make([][]string, 0, len(rows))
	for _, inst := range rows {
		dto := inst.ToDTO()
		if portal {
			dto = dto.ForTenant()
		}
		name := dto.SKUName
		if name == "" {
			name = dto.SKUCode
		}
		out = append(out, []string{
			dto.InstanceID,
			resourceTypeText(dto.ResourceType),
			name,
			dto.SKUCode,
			resourceStatusText(dto.Status),
			dto.ProvisioningID,
			bindingCell(dto.Bindings),
			formatExportInstant(dto.CreatedAt),
		})
	}
	return csvFile(header, out), len(out), nil
}

type reconExportRow struct {
	TicketNo   string `json:"ticket_no"`
	BillNo     string `json:"bill_no"`
	TenantID   int64  `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
	Status     string `json:"status"`
	AmountGap  string `json:"amount_gap"`
	TokenGap   int64  `json:"token_gap"`
	FundsGap   string `json:"funds_gap"`
	CreatedAt  string `json:"created_at"`
}

type reconExportPage struct {
	Items []reconExportRow `json:"items"`
	Total int              `json:"total"`
}

func (s *Server) renderReconCSV(ctx context.Context, task store.ExportTask) ([]byte, int, error) {
	if s.Billing == nil {
		return nil, 0, errBillingMissing
	}
	filters := decodeExportFilters(task.FiltersJSON)
	rows, err := collectExport(func(page, size int) ([]reconExportRow, int, error) {
		q := url.Values{}
		q.Set("page", strconv.Itoa(page))
		q.Set("page_size", strconv.Itoa(size))
		for _, key := range []string{"status", "bill_no", "q", "sort", "order", "from", "to"} {
			if filters[key] != "" {
				q.Set(key, filters[key])
			}
		}
		var body reconExportPage
		if err := s.Billing.Get(ctx, "/internal/v1/recon-tickets", q, &body); err != nil {
			return nil, 0, err
		}
		return body.Items, body.Total, nil
	})
	if err != nil {
		return nil, 0, err
	}
	header := []string{"工单", "账单", "租户", "金额差", "token 差", "资金差", "状态", "创建时间"}
	out := make([][]string, 0, len(rows))
	for _, row := range rows {
		status := "已关闭"
		if row.Status == "open" {
			status = "未关闭"
		}
		out = append(out, []string{
			row.TicketNo,
			row.BillNo,
			namedOrID(row.TenantName, row.TenantID, ""),
			row.AmountGap,
			strconv.FormatInt(row.TokenGap, 10),
			row.FundsGap,
			status,
			formatExportInstant(row.CreatedAt),
		})
	}
	return csvFile(header, out), len(out), nil
}

func (s *Server) tenantLabel(id int64, cache map[int64]string) string {
	if id <= 0 {
		return ""
	}
	if label, ok := cache[id]; ok {
		return label
	}
	label := "#" + strconv.FormatInt(id, 10)
	if s.Store != nil {
		if tenant, err := s.Store.GetTenant(id); err == nil && tenant.Name != "" {
			label = tenant.Name
		}
	}
	cache[id] = label
	return label
}
