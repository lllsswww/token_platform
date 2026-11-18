package controlplane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Export kinds are the six lists that already had a current-page CSV button.
const (
	exportAudit        = "audit"
	exportMetering     = "metering"
	exportProvisioning = "provisioning"
	exportResource     = "resource"
	exportRecon        = "recon_ticket"
	exportTenant       = "tenant"
)

// exportCapability is the read capability of the list the file is taken from.
var exportCapability = map[string]string{
	exportAudit:        "audit.read",
	exportMetering:     "metering.read",
	exportProvisioning: "provisioning.read",
	exportResource:     "provisioning.read",
	exportRecon:        "bill.read",
	exportTenant:       "tenant.read",
}

// exportFileTitle is the download name, the same words as the console button.
var exportFileTitle = map[string]string{
	exportAudit:        "审计",
	exportMetering:     "计量",
	exportProvisioning: "开通任务",
	exportResource:     "资源",
	exportRecon:        "对账工单",
	exportTenant:       "租户",
}

var exportFilterKeys = map[string]map[string]bool{
	exportAudit:        {"actor_user_id": true, "action": true, "from": true, "to": true},
	exportMetering:     {"tenant_id": true, "model": true, "channel_id": true, "from": true, "to": true},
	exportProvisioning: {"status": true, "q": true, "tenant_id": true, "from": true, "to": true},
	exportResource:     {"status": true, "resource_type": true, "sku_code": true, "cluster": true, "q": true, "tenant_id": true, "from": true, "to": true},
	exportRecon:        {"status": true, "bill_no": true, "q": true, "sort": true, "order": true, "from": true, "to": true},
	exportTenant:       {"q": true, "sort": true, "order": true, "from": true, "to": true},
}

var exportSortKeys = map[string]map[string]bool{
	exportTenant: {"id": true, "name": true, "status": true, "created_at": true},
	exportRecon:  {"created_at": true, "closed_at": true, "ticket_no": true, "bill_no": true, "status": true, "tenant": true},
}

// normalizeExportFilters checks the request filters and returns the canonical
// object that is stored, queried and fingerprinted. page and page_size are
// dropped: an export is the whole match, not one page. Unknown keys are an
// error, so a typo cannot silently export everything.
func normalizeExportFilters(kind string, raw map[string]any, scopeTenantID int64) (map[string]string, error) {
	allowed := exportFilterKeys[kind]
	if allowed == nil {
		return nil, fmt.Errorf("不认识的导出类型")
	}
	out := map[string]string{}
	if len(raw) > 20 {
		return nil, fmt.Errorf("筛选条件过多")
	}
	for key, value := range raw {
		key = strings.TrimSpace(key)
		if key == "page" || key == "page_size" {
			continue
		}
		if !allowed[key] {
			return nil, fmt.Errorf("不认识的筛选条件：%s", key)
		}
		text, ok := exportScalar(value)
		if !ok {
			return nil, fmt.Errorf("筛选条件 %s 不是文本或数字", key)
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		out[key] = text
	}
	var err error
	switch kind {
	case exportAudit:
		if out["actor_user_id"], err = normExportID(out["actor_user_id"], "actor_user_id"); err != nil {
			return nil, err
		}
		out["action"] = clipExport(out["action"], 64)
	case exportMetering:
		if out["tenant_id"], err = normExportID(out["tenant_id"], "tenant_id"); err != nil {
			return nil, err
		}
		if out["channel_id"], err = normExportID(out["channel_id"], "channel_id"); err != nil {
			return nil, err
		}
		out["model"] = clipExport(out["model"], 128)
	case exportProvisioning:
		if out["tenant_id"], err = normExportID(out["tenant_id"], "tenant_id"); err != nil {
			return nil, err
		}
		out["status"] = clipExport(collapseCSV(out["status"]), 128)
		out["q"] = clipExport(out["q"], 100)
	case exportResource:
		if out["tenant_id"], err = normExportID(out["tenant_id"], "tenant_id"); err != nil {
			return nil, err
		}
		out["status"] = clipExport(collapseCSV(out["status"]), 128)
		out["resource_type"] = clipExport(out["resource_type"], 32)
		out["sku_code"] = clipExport(out["sku_code"], 64)
		out["cluster"] = clipExport(out["cluster"], 256)
		out["q"] = clipExport(out["q"], 100)
	case exportRecon:
		out["status"] = clipExport(out["status"], 32)
		out["bill_no"] = clipExport(out["bill_no"], 64)
		out["q"] = clipExport(out["q"], 100)
		out["sort"], out["order"] = normExportSort(kind, out["sort"], out["order"])
	case exportTenant:
		out["q"] = clipExport(out["q"], 100)
		out["sort"], out["order"] = normExportSort(kind, out["sort"], out["order"])
	}
	if err != nil {
		return nil, err
	}
	windowMode := exportWindowCreated
	if kind == exportMetering {
		windowMode = exportWindowInstant
	}
	if out["from"], out["to"], err = normExportWindow(out["from"], out["to"], windowMode); err != nil {
		return nil, err
	}
	if scopeTenantID > 0 {
		switch kind {
		case exportMetering, exportProvisioning, exportResource:
			out["tenant_id"] = strconv.FormatInt(scopeTenantID, 10)
		}
		if kind == exportResource {
			delete(out, "cluster")
		}
	}
	for key, value := range out {
		if strings.TrimSpace(value) == "" {
			delete(out, key)
		}
	}
	return out, nil
}

const (
	exportWindowCreated = "created" // from inclusive, to exclusive; a date as to covers that local day
	exportWindowInstant = "instant" // the metering list: the instant as given, a bare date is UTC midnight
)

func normExportWindow(from, to, mode string) (string, string, error) {
	start, err := parseExportBound(from, false, mode)
	if err != nil {
		return "", "", fmt.Errorf("时间格式不正确：from")
	}
	end, err := parseExportBound(to, true, mode)
	if err != nil {
		return "", "", fmt.Errorf("时间格式不正确：to")
	}
	if !start.IsZero() && !end.IsZero() && !end.After(start) {
		return "", "", fmt.Errorf("结束时间必须晚于开始时间")
	}
	return formatBound(start), formatBound(end), nil
}

func parseExportBound(raw string, upper bool, mode string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	if mode == exportWindowInstant {
		if t, err := time.Parse("2006-01-02T15:04:05", raw); err == nil {
			return t.UTC(), nil
		}
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			return t.UTC(), nil
		}
		return time.Time{}, fmt.Errorf("bad time")
	}
	if d, err := time.ParseInLocation("2006-01-02", raw, time.Local); err == nil {
		if upper {
			d = d.AddDate(0, 0, 1)
		}
		return d, nil
	}
	return time.Time{}, fmt.Errorf("bad time")
}

func formatBound(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func normExportID(raw, name string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return "", fmt.Errorf("%s 不正确", name)
	}
	return strconv.FormatInt(n, 10), nil
}

func normExportSort(kind, sortKey, order string) (string, string) {
	sortKey = strings.ToLower(strings.TrimSpace(sortKey))
	order = strings.ToLower(strings.TrimSpace(order))
	if !exportSortKeys[kind][sortKey] {
		return "", ""
	}
	if order != "desc" {
		order = "asc"
	}
	return sortKey, order
}

func collapseCSV(raw string) string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" && len(out) < 10 {
			out = append(out, part)
		}
	}
	return strings.Join(out, ",")
}

func exportScalar(value any) (string, bool) {
	switch v := value.(type) {
	case nil:
		return "", true
	case string:
		return v, true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) {
			return "", false
		}
		return strconv.FormatInt(int64(v), 10), true
	case json.Number:
		return v.String(), true
	default:
		return "", false
	}
}

func exportFiltersJSON(filters map[string]string) string {
	if filters == nil {
		filters = map[string]string{}
	}
	raw, err := json.Marshal(filters)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// exportFingerprint identifies one export for one person. The same person,
// kind, scope and filters share one in-flight task.
func exportFingerprint(actorID, scopeTenantID int64, kind string, filters map[string]string) string {
	keys := make([]string, 0, len(filters))
	for key, value := range filters {
		if strings.TrimSpace(value) != "" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%s|", actorID, scopeTenantID, kind)
	for _, key := range keys {
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(filters[key])
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func decodeExportFilters(raw string) map[string]string {
	out := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return map[string]string{}
	}
	return out
}

func exportBoundTime(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("bad stored time")
}
