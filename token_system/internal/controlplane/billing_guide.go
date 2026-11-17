package controlplane

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

func failChargeLabel(policy string) string {
	if policy == "input_only" {
		return "失败只收输入"
	}
	return "失败免计费"
}

func (s *Server) billingGuide(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		if raw := strings.TrimSpace(c.Query("tenant_id")); raw != "" {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || id <= 0 {
				fail(c, http.StatusBadRequest, "tenant_id is required")
				return
			}
			tenantID = id
		}
	}
	if tenantID <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return
	}
	if s.denyIfOutsideScope(c, tenantID) {
		return
	}
	t, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	skus := []catalog.SKUDTO{}
	if s.Catalog != nil {
		items, err := s.Catalog.ListCatalog(c.Request.Context(), "", "on_sale")
		if err == nil {
			for _, sku := range items {
				dto := sku.ToDTO()
				if scoped {
					dto = dto.ForTenant()
				}
				skus = append(skus, dto)
			}
		}
	}
	wallets := []any{}
	if cli := s.billingClient(); cli != nil {
		var out gin.H
		q := url.Values{}
		q.Set("tenant_id", strconv.FormatInt(tenantID, 10))
		if err := cli.Get(c.Request.Context(), "/internal/v1/credits", q, &out); err == nil {
			if items, ok := out["items"].([]any); ok {
				for _, item := range items {
					row, ok := item.(map[string]any)
					if !ok {
						continue
					}
					if kind, _ := row["kind"].(string); kind != "" && kind != "gift" {
						continue
					}
					wallets = append(wallets, item)
				}
			}
		}
	}
	mode := "预付"
	if t.BillingMode == "postpay" {
		mode = "后付费"
	}
	c.JSON(http.StatusOK, gin.H{
		"tenant": gin.H{
			"id":                  t.ID,
			"name":                t.Name,
			"billing_mode":        t.BillingMode,
			"billing_mode_label":  mode,
			"fail_charge_policy":  t.FailChargePolicy,
			"fail_charge_label":   failChargeLabel(t.FailChargePolicy),
			"billing_cycle":       t.BillingCycle,
			"metering_window":     t.MeteringWindow,
			"settlement_currency": t.SettlementCurrency,
			"grace_days":          t.GraceDays,
			"status":              t.Status,
		},
		"items":   skus,
		"wallets": wallets,
		"rules": []string{
			"Token 按实际用量计费，定价单位是元 / 百万 tokens。",
			"用量按计量窗口汇总（默认小时），账单按出账周期出具（默认按月）。按时、按分不会单独出账单。",
			"扣费顺序：赠送余额 → 账户余额。未用完的赠送余额到期作废，不结转到下一账期。",
			"包月 GPU / 存储 / 网络只覆盖该规格本身。对话 Token 仍按量另计，不会因为买了包月机器而免 Token。",
			"赠送余额不够时，按已发布单价从账户余额扣费。",
			"调用失败默认全额释放预冻结、不计费。可改为只收输入 Token，输出不计，多冻的额度退回。",
			"成功调用按实际用量结算。低于预冻结的差额退回；超出部分在余额或后付信用额度内补扣，补不齐的记入异常。",
			"账单出具后即作为开票依据。用量争议走红字调整，金额退回余额，不改原账单。",
			"映射上的上游单价只进成本账单。成本系数仍只用于选路，不是客户售价。",
		},
	})
}
