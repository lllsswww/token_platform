package controlplane

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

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
				skus = append(skus, sku.ToDTO())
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
				wallets = items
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
			"billing_cycle":       t.BillingCycle,
			"metering_window":     t.MeteringWindow,
			"settlement_currency": t.SettlementCurrency,
			"grace_days":          t.GraceDays,
			"status":              t.Status,
		},
		"items":   skus,
		"wallets": wallets,
		"rules": []string{
			"Token 按实际用量计费，刊例单位是元 / 百万 tokens。",
			"用量按计量窗口汇总（默认小时），账单按出账周期出具（默认按月）。按时、按分不会单独出账单。",
			"扣费顺序：赠送额度 → 套餐包 → 现金。未用完的免费额度到期作废，不结转到下一账期。",
			"包月 GPU / 存储 / 网络只覆盖该规格本身。对话 Token 仍按量另计，不会因为买了包月机器而免 Token。",
			"超出免费额度和套餐包之后，按已发布单价从余额 Freeze / Charge。",
		},
	})
}
