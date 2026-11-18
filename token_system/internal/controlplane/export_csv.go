package controlplane

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"token_system/internal/catalog"
)

// exportPageSize is how many rows one read of a list takes while a file is
// built. It stays within every list's page cap (100). Tests lower it to prove
// a result that spans more than one page is written in full.
var exportPageSize = 100

// exportMaxRows is the most rows one file will hold. A larger match fails the
// task instead of writing a shortened file.
const exportMaxRows = 100000

func collectExport[T any](fetch func(page, size int) ([]T, int, error)) ([]T, error) {
	var all []T
	total := 0
	maxPages := exportMaxRows/exportPageSize + 2
	for page := 1; page <= maxPages; page++ {
		items, n, err := fetch(page, exportPageSize)
		if err != nil {
			return nil, err
		}
		if page == 1 {
			total = n
			if total > exportMaxRows {
				return nil, errExportTooLarge
			}
		}
		all = append(all, items...)
		if len(items) == 0 || len(all) >= total {
			if len(all) != total {
				return nil, errExportShort
			}
			return all, nil
		}
	}
	return nil, errExportTooLarge
}

// csvText is one cell. A leading = + - @ tab or CR that is not a real number
// gets an apostrophe so Excel does not run it as a formula. The same rule is
// in web/src/csv-export.js.
func csvText(value string) string {
	if value == "" {
		return ""
	}
	if strings.ContainsAny(value[:1], "=+-@\t\r") {
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return "'" + value
		}
	}
	return value
}

func csvCell(value string) string {
	text := csvText(value)
	if strings.ContainsAny(text, "\",\r\n") {
		return `"` + strings.ReplaceAll(text, `"`, `""`) + `"`
	}
	return text
}

// csvFile is a UTF-8 CSV with a BOM and CRLF lines, so Excel shows Chinese.
func csvFile(header []string, rows [][]string) []byte {
	var b bytes.Buffer
	b.WriteString("\uFEFF")
	writeCSVLine(&b, header)
	for _, row := range rows {
		writeCSVLine(&b, row)
	}
	return b.Bytes()
}

func writeCSVLine(b *bytes.Buffer, cells []string) {
	for i, cell := range cells {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(csvCell(cell))
	}
	b.WriteString("\r\n")
}

func formatExportTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(time.Local).Format("2006-01-02 15:04:05")
}

func formatExportInstant(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return formatExportTime(t)
		}
	}
	return raw
}

func tenantStatusText(status, reason string) string {
	switch status {
	case "grace_period":
		return "宽限"
	case "suspended", "disabled":
		if reason == "arrears" {
			return "欠费停用"
		}
		return "停用"
	case "data_retention", "archived":
		return status
	default:
		return "启用"
	}
}

func billingModeText(mode string) string {
	if mode == "postpay" {
		return "后付费"
	}
	return "预付"
}

func failChargeText(policy string) string {
	if policy == "input_only" {
		return "失败只收输入"
	}
	return "失败免计费"
}

func billingCycleText(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "daily":
		return "按日"
	case "weekly":
		return "按周"
	case "monthly":
		return "按月"
	case "quarterly":
		return "按季"
	case "yearly":
		return "按年"
	default:
		if code == "" {
			return "按月"
		}
		return code
	}
}

func meteringWindowText(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "minutely":
		return "按分钟汇总"
	case "hourly", "":
		return "按小时汇总"
	default:
		return code
	}
}

func jobStatusText(status string) string {
	switch status {
	case "PENDING":
		return "等待"
	case "PROVISIONING":
		return "开通中"
	case "ACTIVE":
		return "已开通"
	case "FAILED":
		return "失败"
	case "ROLLED_BACK":
		return "已回滚"
	case "PARTIAL":
		return "部分回滚"
	default:
		return status
	}
}

func resourceStatusText(status string) string {
	switch status {
	case "CREATING":
		return "开通中"
	case "RUNNING":
		return "运行中"
	case "RELEASED":
		return "已释放"
	case "FAILED":
		return "失败"
	default:
		return status
	}
}

func resourceTypeText(kind string) string {
	switch kind {
	case "token":
		return "Token"
	case "compute":
		return "GPU"
	case "storage":
		return "存储"
	case "network":
		return "网络"
	default:
		return kind
	}
}

func exportDuration(start, end time.Time, hasStart, hasEnd bool) string {
	if !hasStart || start.IsZero() {
		return ""
	}
	if !hasEnd || end.IsZero() {
		return "进行中"
	}
	ms := end.Sub(start).Milliseconds()
	if ms < 0 {
		return ""
	}
	if ms < 1000 {
		return "<1 秒"
	}
	sec := int((ms + 500) / 1000)
	if sec < 60 {
		return strconv.Itoa(sec) + " 秒"
	}
	min := sec / 60
	if min < 60 {
		return strconv.Itoa(min) + " 分 " + strconv.Itoa(sec%60) + " 秒"
	}
	return strconv.Itoa(min/60) + " 时 " + strconv.Itoa(min%60) + " 分"
}

// skuSummary matches the console cell: plan names, else instance names.
func skuSummary(plan json.RawMessage, instances []catalog.InstanceDTO) string {
	type item struct {
		Name string `json:"name"`
		Code string `json:"sku_code"`
		Qty  string `json:"quantity"`
	}
	var items []item
	_ = json.Unmarshal(plan, &items)
	parts := make([]string, 0, len(items))
	for _, it := range items {
		name := it.Name
		if name == "" {
			name = it.Code
		}
		if name == "" {
			continue
		}
		if n, err := strconv.ParseFloat(it.Qty, 64); err == nil && n > 1 {
			name = name + " ×" + strconv.FormatFloat(n, 'f', -1, 64)
		}
		parts = append(parts, name)
	}
	if len(parts) == 0 {
		for _, inst := range instances {
			name := inst.SKUName
			if name == "" {
				name = inst.SKUCode
			}
			if name != "" {
				parts = append(parts, name)
			}
		}
	}
	if len(parts) == 0 {
		return ""
	}
	const maxShow = 99
	if len(parts) <= maxShow {
		return strings.Join(parts, "、")
	}
	return strings.Join(parts[:maxShow], "、") + " 等 " + strconv.Itoa(len(parts)) + " 项"
}

func instanceCell(instances []catalog.InstanceDTO) string {
	parts := make([]string, 0, len(instances))
	for _, inst := range instances {
		parts = append(parts, inst.SKUCode+":"+inst.Status)
	}
	return strings.Join(parts, "; ")
}

func bindingCell(bindings []catalog.Binding) string {
	parts := make([]string, 0, len(bindings))
	for _, b := range bindings {
		parts = append(parts, b.BindType+"→"+b.BindInstanceID)
	}
	return strings.Join(parts, "; ")
}

func namedOrID(name string, id int64, empty string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	if id > 0 {
		return "#" + strconv.FormatInt(id, 10)
	}
	return empty
}

func clipExport(s string, max int) string {
	if max < 1 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}
