package controlplane

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/store"
	"token_system/internal/usage"

	"github.com/gin-gonic/gin"
)

const (
	resourceSamplePageDefault = 20
	resourceSamplePageMax     = 50

	costSourceSKU   = "sku"
	costSourceModel = "model"
)

// resourceSample is one existing usage_event for a resource instance.
// It carries time, quantity and where the fee comes from. It does not carry money:
// usage_event has no cost columns.
type resourceSample struct {
	RequestID     string `json:"request_id"`
	At            string `json:"at"`
	SampleFrom    string `json:"sample_from,omitempty"`
	SampleTo      string `json:"sample_to,omitempty"`
	Usage         string `json:"usage"`
	UsageUnit     string `json:"usage_unit"`
	CostSource    string `json:"cost_source"`
	CostSourceRef string `json:"cost_source_ref,omitempty"`
}

func (s *Server) listResourceSamples(c *gin.Context) {
	cat := s.requireCatalog(c)
	if cat == nil {
		return
	}
	item, err := cat.Store.GetInstance(c.Request.Context(), c.Param("id"))
	if err != nil {
		failCatalog(c, err)
		return
	}
	if s.denyIfOutsideScope(c, item.TenantID) {
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "metering store is not configured", "SERVICE_UNAVAILABLE")
		return
	}
	page, size := clampSamplePage(intQuery(c, "page", 1), intQuery(c, "page_size", resourceSamplePageDefault))
	rows, total, err := s.Store.ListResourceUsageSamples(item.InstanceID, item.TenantID, page, size)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]resourceSample, 0, len(rows))
	for _, row := range rows {
		items = append(items, sampleFromUsage(row, item.SKUCode))
	}
	c.JSON(http.StatusOK, gin.H{
		"items":     items,
		"total":     total,
		"page":      page,
		"page_size": size,
	})
}

func clampSamplePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = resourceSamplePageDefault
	}
	if size > resourceSamplePageMax {
		size = resourceSamplePageMax
	}
	return page, size
}

// sampleFromUsage reads a stored metering row. GPU occupancy and resource
// quantity are priced from the SKU (the instance's code fills a blank on the
// event, which is what billing looks up). Anything else is a model call.
func sampleFromUsage(row store.UsageRow, instanceSKU string) resourceSample {
	out := resourceSample{
		RequestID:  row.RequestID,
		At:         row.CreatedAt.UTC().Format(time.RFC3339Nano),
		Usage:      "0",
		UsageUnit:  "token",
		CostSource: costSourceModel,
	}
	if cu, ok := usage.ParseComputeUsage(row.ExtraUsage); ok {
		out.Usage = formatQty(cu.GPUSeconds)
		out.UsageUnit = "gpu_second"
		out.SampleFrom = strings.TrimSpace(cu.SampleFrom)
		out.SampleTo = strings.TrimSpace(cu.SampleTo)
		out.CostSource = costSourceSKU
		out.CostSourceRef = firstNonEmpty(row.SKUCode, instanceSKU)
		return out
	}
	if isResourceMeterID(row.RequestID) {
		out.CostSource = costSourceSKU
		out.CostSourceRef = firstNonEmpty(row.SKUCode, instanceSKU)
		if q, ok := usage.ParseQuantity(row.ExtraUsage); ok {
			out.Usage = formatQty(q)
			out.UsageUnit = "quantity"
			return out
		}
		if row.TotalTokens > 0 {
			out.Usage = strconv.FormatInt(row.TotalTokens, 10)
			out.UsageUnit = "token"
			return out
		}
		out.Usage = "0"
		out.UsageUnit = "quantity"
		return out
	}
	if q, ok := usage.ParseQuantity(row.ExtraUsage); ok && row.TotalTokens == 0 {
		out.Usage = formatQty(q)
		out.UsageUnit = "quantity"
		out.CostSource = costSourceSKU
		out.CostSourceRef = firstNonEmpty(row.SKUCode, instanceSKU)
		return out
	}
	out.Usage = strconv.FormatInt(row.TotalTokens, 10)
	out.UsageUnit = "token"
	out.CostSource = costSourceModel
	out.CostSourceRef = strings.TrimSpace(row.Model)
	return out
}

func isResourceMeterID(requestID string) bool {
	switch {
	case strings.HasPrefix(requestID, "compute:"),
		strings.HasPrefix(requestID, "storage:"),
		strings.HasPrefix(requestID, "network:"):
		return true
	default:
		return false
	}
}

func formatQty(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
