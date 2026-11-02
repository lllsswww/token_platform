package catalog

import "strings"

const (
	UnitMillionTokens = "million_tokens"
	UnitGPUSecond     = "gpu_second"
	UnitMonth         = "month"
	UnitGB            = "gb"
	UnitGBMonth       = "gb_month"
	UnitMbps          = "mbps"
	UnitRequest       = "request"
	UnitImage         = "image"
	UnitVideoSecond   = "video_second"
	UnitChars10k      = "chars_10k"
)

type BillUnit struct {
	Value string
	Label string
	Hint  string
}

var BillUnits = []BillUnit{
	{UnitMillionTokens, "百万 tokens", "对话 / 补全按 token 计量，定价按百万 tokens 展示。"},
	{UnitGPUSecond, "GPU·秒", "按占用秒数 × 卡数。"},
	{UnitMonth, "月", "包月规格，到期再出下一期。"},
	{UnitGB, "GB", "按存储容量计量。"},
	{UnitGBMonth, "GB·月", "包月存储容量。"},
	{UnitMbps, "Mbps", "按带宽规格。"},
	{UnitRequest, "次", "按调用次数。"},
	{UnitImage, "张", "按生成图片张数。"},
	{UnitVideoSecond, "秒", "按视频时长。"},
	{UnitChars10k, "万字符", "按处理字符数（每 1 万）。"},
}

func DefaultBillUnit(resourceType, billingMode string) string {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case TypeToken:
		return UnitMillionTokens
	case TypeCompute:
		if billingMode == BillSubscription {
			return UnitMonth
		}
		return UnitGPUSecond
	case TypeStorage:
		if billingMode == BillSubscription {
			return UnitGBMonth
		}
		return UnitGB
	case TypeNetwork:
		if billingMode == BillSubscription {
			return UnitMonth
		}
		return UnitMbps
	default:
		return UnitRequest
	}
}

func NormalizeBillUnit(raw, resourceType, billingMode string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return DefaultBillUnit(resourceType, billingMode)
	}
	for _, u := range BillUnits {
		if u.Value == raw {
			return raw
		}
	}
	return DefaultBillUnit(resourceType, billingMode)
}

func BillUnitLabel(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	for _, u := range BillUnits {
		if u.Value == code {
			return u.Label
		}
	}
	return code
}
