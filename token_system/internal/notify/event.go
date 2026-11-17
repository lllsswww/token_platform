package notify

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	TypeQuota           = "quota.threshold"
	TypeGrace           = "billing.grace"
	TypeSuspended       = "billing.suspended"
	TypeProvisionFailed = "provisioning.failed"
	// TypeForceReleased tells a tenant that the platform released resources of
	// theirs that were stuck in a failed provisioning.
	TypeForceReleased   = "provisioning.force_released"
	TypeBillIssued      = "bill.issued"
	TypeRestored        = "billing.restored"
	TypeRecharge        = "recharge.confirmed"
	TypeKYC             = "kyc.decided"
	TypeInvite          = "member.invite"
	ChannelInbox        = "inbox"
	ChannelEmail        = "email"
	ChannelFeishu       = "feishu"
	IngressKey          = "notify:ingress"
	MaxDeliveryAttempts = 5
	CategoryQuota       = "quota"
	CategoryBilling     = "billing"
	CategoryProvision   = "provisioning"
	CategoryAccount     = "account"
	LevelHigh           = "high"
	LevelNormal         = "normal"
)

// Action is a portal jump. Cap is not serialized; the handler omits Action when the session lacks it.
type Action struct {
	Label string  `json:"label"`
	Path  string  `json:"path"`
	Cap   string  `json:"-"`
	Alt   *Action `json:"-"`
}

// Event is one customer notice. DedupKey is unique for the whole table.
type Event struct {
	Type     string          `json:"type"`
	TenantID int64           `json:"tenant_id"`
	DedupKey string          `json:"dedup_key"`
	Payload  json.RawMessage `json:"payload"`
}

type QuotaFact struct {
	Scope    string
	ScopeID  int64
	TenantID int64
	Period   string
	Used     int64
	Limit    int64
	Pct      int
}

type Recipient struct {
	UserID int64
	Email  string
}

type deliveryDraft struct {
	UserID  int64
	Channel string
}

type fanout struct {
	Inboxes    []int64
	Deliveries []deliveryDraft
}

func KnownTypes() []string {
	return []string{
		TypeQuota, TypeGrace, TypeSuspended, TypeBillIssued, TypeRestored, TypeRecharge,
		TypeProvisionFailed, TypeForceReleased, TypeKYC, TypeInvite,
	}
}

func ToggleChannels() []string {
	return []string{ChannelEmail, ChannelFeishu}
}

func knownType(typ string) bool {
	switch typ {
	case TypeQuota, TypeGrace, TypeSuspended, TypeProvisionFailed, TypeForceReleased, TypeBillIssued, TypeRestored, TypeRecharge, TypeKYC, TypeInvite:
		return true
	default:
		return false
	}
}

func ValidType(typ string) bool {
	return knownType(strings.TrimSpace(typ))
}

func ValidCategory(cat string) bool {
	switch strings.TrimSpace(cat) {
	case "", CategoryQuota, CategoryBilling, CategoryProvision, CategoryAccount:
		return true
	default:
		return false
	}
}

func QuotaDedup(tenantID int64, period string, pct int) string {
	return fmt.Sprintf("quota:%d:%s:%d", tenantID, period, pct)
}

func FromQuota(f QuotaFact) (Event, bool) {
	tenantID := f.TenantID
	if tenantID <= 0 && f.Scope == "tenant" {
		tenantID = f.ScopeID
	}
	if tenantID <= 0 || f.Pct <= 0 {
		return Event{}, false
	}
	period := strings.TrimSpace(f.Period)
	if period == "" {
		period = time.Now().UTC().Format("200601")
	}
	raw, _ := json.Marshal(map[string]any{
		"scope":    f.Scope,
		"scope_id": f.ScopeID,
		"period":   period,
		"pct":      f.Pct,
		"used":     f.Used,
		"limit":    f.Limit,
	})
	return Event{
		Type:     TypeQuota,
		TenantID: tenantID,
		DedupKey: QuotaDedup(tenantID, period, f.Pct),
		Payload:  raw,
	}, true
}

// BillingEvent maps a tenant status written by arrears. billNo is part of the dedup key.
func BillingEvent(tenantID int64, tenantStatus, billNo string) (Event, bool) {
	billNo = strings.TrimSpace(billNo)
	if tenantID <= 0 || billNo == "" {
		return Event{}, false
	}
	var typ, tag string
	switch tenantStatus {
	case "grace_period":
		typ, tag = TypeGrace, "grace"
	case "suspended":
		typ, tag = TypeSuspended, "suspended"
	default:
		return Event{}, false
	}
	raw, _ := json.Marshal(map[string]string{
		"bill_no": billNo,
		"status":  tenantStatus,
	})
	return Event{
		Type:     typ,
		TenantID: tenantID,
		DedupKey: fmt.Sprintf("billing:%d:%s:%s", tenantID, billNo, tag),
		Payload:  raw,
	}, true
}

func BillIssuedEvent(tenantID int64, billNo string) (Event, bool) {
	billNo = strings.TrimSpace(billNo)
	if tenantID <= 0 || billNo == "" {
		return Event{}, false
	}
	raw, _ := json.Marshal(map[string]string{"bill_no": billNo})
	return Event{
		Type:     TypeBillIssued,
		TenantID: tenantID,
		DedupKey: fmt.Sprintf("bill:%d:%s:issued", tenantID, billNo),
		Payload:  raw,
	}, true
}

func RestoredEvent(tenantID int64, billNo string) (Event, bool) {
	billNo = strings.TrimSpace(billNo)
	if tenantID <= 0 || billNo == "" {
		return Event{}, false
	}
	raw, _ := json.Marshal(map[string]string{"bill_no": billNo, "status": "active"})
	return Event{
		Type:     TypeRestored,
		TenantID: tenantID,
		DedupKey: fmt.Sprintf("billing:%d:%s:restored", tenantID, billNo),
		Payload:  raw,
	}, true
}

func RechargeEvent(tenantID int64, rechargeNo, amount string) (Event, bool) {
	rechargeNo = strings.TrimSpace(rechargeNo)
	if tenantID <= 0 || rechargeNo == "" {
		return Event{}, false
	}
	raw, _ := json.Marshal(map[string]string{
		"recharge_no": rechargeNo,
		"amount":      strings.TrimSpace(amount),
	})
	return Event{
		Type:     TypeRecharge,
		TenantID: tenantID,
		DedupKey: "recharge:" + rechargeNo,
		Payload:  raw,
	}, true
}

func KYCEvent(tenantID, kycID int64, decision, reason string) (Event, bool) {
	decision = strings.TrimSpace(decision)
	if tenantID <= 0 || kycID <= 0 || (decision != "approve" && decision != "reject") {
		return Event{}, false
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	raw, _ := json.Marshal(map[string]string{
		"kyc_id":   fmt.Sprintf("%d", kycID),
		"decision": decision,
		"reason":   strings.TrimSpace(reason),
	})
	return Event{
		Type:     TypeKYC,
		TenantID: tenantID,
		DedupKey: fmt.Sprintf("kyc:%d:%s", kycID, decision),
		Payload:  raw,
	}, true
}

func ProvisionEvent(tenantID int64, provisioningID, orderNo, reason string) (Event, bool) {
	provisioningID = strings.TrimSpace(provisioningID)
	if tenantID <= 0 || provisioningID == "" {
		return Event{}, false
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	raw, _ := json.Marshal(map[string]string{
		"provisioning_id": provisioningID,
		"order_no":        strings.TrimSpace(orderNo),
		"reason":          reason,
	})
	return Event{
		Type:     TypeProvisionFailed,
		TenantID: tenantID,
		DedupKey: "provisioning:" + provisioningID,
		Payload:  raw,
	}, true
}

// ForceReleaseEvent tells the tenant that the platform released the resources of
// provisioning task provisioningID. One task is force-released at most once
// (a released task is never retried), so the task id alone is a safe dedup key.
func ForceReleaseEvent(tenantID int64, provisioningID, orderNo, reason string) (Event, bool) {
	provisioningID = strings.TrimSpace(provisioningID)
	if tenantID <= 0 || provisioningID == "" {
		return Event{}, false
	}
	reason = strings.TrimSpace(reason)
	if r := []rune(reason); len(r) > 200 {
		reason = string(r[:200])
	}
	raw, _ := json.Marshal(map[string]string{
		"provisioning_id": provisioningID,
		"order_no":        strings.TrimSpace(orderNo),
		"reason":          reason,
	})
	return Event{
		Type:     TypeForceReleased,
		TenantID: tenantID,
		DedupKey: "provisioning.force_released:" + provisioningID,
		Payload:  raw,
	}, true
}

func InviteEvent(inboxTenantID, inviteID int64, tenantName string) (Event, bool) {
	if inboxTenantID <= 0 || inviteID <= 0 {
		return Event{}, false
	}
	raw, _ := json.Marshal(map[string]any{
		"tenant_name": strings.TrimSpace(tenantName),
		"invite_id":   inviteID,
	})
	return Event{
		Type:     TypeInvite,
		TenantID: inboxTenantID,
		DedupKey: fmt.Sprintf("invite:%d", inviteID),
		Payload:  raw,
	}, true
}

func validEvent(ev Event) bool {
	if !knownType(ev.Type) || ev.TenantID <= 0 {
		return false
	}
	key := strings.TrimSpace(ev.DedupKey)
	return key != "" && len(key) <= 191
}

// buildPlan always writes inbox. Email and Feishu follow the subscription flags.
func buildPlan(people []Recipient, emailOn, feishuOn bool) fanout {
	out := fanout{}
	for _, p := range people {
		if p.UserID <= 0 {
			continue
		}
		out.Inboxes = append(out.Inboxes, p.UserID)
		if emailOn && strings.TrimSpace(p.Email) != "" {
			out.Deliveries = append(out.Deliveries, deliveryDraft{UserID: p.UserID, Channel: ChannelEmail})
		}
	}
	if feishuOn && len(out.Inboxes) > 0 {
		out.Deliveries = append(out.Deliveries, deliveryDraft{Channel: ChannelFeishu})
	}
	return out
}

func NormalizeSub(typ, channel, status string) (string, string, string, error) {
	typ = strings.TrimSpace(typ)
	channel = strings.TrimSpace(channel)
	status = strings.TrimSpace(status)
	if !knownType(typ) {
		return "", "", "", fmt.Errorf("unknown event type")
	}
	if channel != ChannelEmail && channel != ChannelFeishu {
		return "", "", "", fmt.Errorf("channel must be email or feishu")
	}
	if status != "on" && status != "off" {
		return "", "", "", fmt.Errorf("status must be on or off")
	}
	return typ, channel, status, nil
}

func TypeLabel(typ string) string {
	switch typ {
	case TypeQuota:
		return "配额阈值"
	case TypeGrace:
		return "进入宽限期"
	case TypeSuspended:
		return "欠费停用"
	case TypeProvisionFailed:
		return "开通失败"
	case TypeForceReleased:
		return "平台已释放资源"
	case TypeBillIssued:
		return "账单已生成"
	case TypeRestored:
		return "欠费已恢复"
	case TypeRecharge:
		return "充值已到账"
	case TypeKYC:
		return "认证审核结果"
	case TypeInvite:
		return "成员邀请"
	default:
		return typ
	}
}

func CategoryOf(typ string) string {
	switch typ {
	case TypeQuota:
		return CategoryQuota
	case TypeGrace, TypeSuspended, TypeBillIssued, TypeRestored, TypeRecharge:
		return CategoryBilling
	case TypeProvisionFailed, TypeForceReleased:
		return CategoryProvision
	case TypeKYC, TypeInvite:
		return CategoryAccount
	default:
		return ""
	}
}

func TypesInCategory(cat string) []string {
	out := make([]string, 0)
	for _, typ := range KnownTypes() {
		if CategoryOf(typ) == cat {
			out = append(out, typ)
		}
	}
	return out
}

func LevelOf(typ string, payload []byte) string {
	switch typ {
	case TypeSuspended, TypeProvisionFailed, TypeForceReleased, TypeKYC:
		return LevelHigh
	case TypeQuota:
		var m map[string]any
		_ = json.Unmarshal(payload, &m)
		if num(m["pct"]) >= 90 {
			return LevelHigh
		}
		return LevelNormal
	default:
		if knownType(typ) {
			return LevelNormal
		}
		return ""
	}
}

// PickAction returns the jump for this event when the session holds the capability.
func PickAction(typ string, has func(string) bool) (Action, bool) {
	if has == nil {
		has = func(string) bool { return false }
	}
	primary, ok := actionFor(typ)
	if !ok {
		return Action{}, false
	}
	if has(primary.Cap) {
		return primary, true
	}
	if primary.Alt != nil && has(primary.Alt.Cap) {
		return *primary.Alt, true
	}
	return Action{}, false
}

func actionFor(typ string) (Action, bool) {
	switch typ {
	case TypeQuota:
		return Action{Label: "查看配额", Path: "/quotas", Cap: "quota.read"}, true
	case TypeGrace, TypeSuspended:
		return Action{
			Label: "去充值", Path: "/recharges", Cap: "recharge.read",
			Alt: &Action{Label: "查看账单", Path: "/billing-details?section=bills", Cap: "bill.read"},
		}, true
	case TypeBillIssued, TypeRestored:
		return Action{Label: "查看账单", Path: "/billing-details?section=bills", Cap: "bill.read"}, true
	case TypeRecharge:
		return Action{Label: "查看充值", Path: "/recharges", Cap: "recharge.read"}, true
	case TypeProvisionFailed, TypeForceReleased:
		return Action{Label: "查看开通", Path: "/provisioning", Cap: "provisioning.read"}, true
	case TypeKYC:
		return Action{Label: "查看认证", Path: "/kyc", Cap: "kyc.read"}, true
	case TypeInvite:
		return Action{Label: "查看邀请", Path: "/account/invites", Cap: "notify.read"}, true
	default:
		return Action{}, false
	}
}

func StatusLabel(status string) string {
	switch status {
	case "pending":
		return "待发送"
	case "sending":
		return "发送中"
	case "sent":
		return "已发送"
	case "failed":
		return "失败待重试"
	case "dead":
		return "死信"
	default:
		return status
	}
}

func ValidDeliveryStatus(status string) bool {
	switch status {
	case "", "pending", "sending", "sent", "failed", "dead":
		return true
	default:
		return false
	}
}

func ValidChannel(channel string) bool {
	switch channel {
	case "", ChannelEmail, ChannelFeishu:
		return true
	default:
		return false
	}
}

// NormalizeFeishuURL accepts one https URL. Empty means delete. The stored value is never returned to the client.
func NormalizeFeishuURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 512 {
		return "", fmt.Errorf("feishu url too long")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("feishu url must be https")
	}
	return raw, nil
}

func ChannelLabel(channel string) string {
	switch channel {
	case ChannelInbox:
		return "站内信"
	case ChannelEmail:
		return "邮件"
	case ChannelFeishu:
		return "飞书"
	default:
		return channel
	}
}

func Present(typ string, payload []byte) (title, summary string) {
	var m map[string]any
	_ = json.Unmarshal(payload, &m)
	switch typ {
	case TypeQuota:
		pct := num(m["pct"])
		title = fmt.Sprintf("配额达到 %d%%", pct)
		summary = fmt.Sprintf("本月已用 %d / %d。", num(m["used"]), num(m["limit"]))
	case TypeGrace:
		title = "账单进入宽限期"
		summary = fmt.Sprintf("账单 %s 已逾期，账户处于宽限期。", str(m["bill_no"]))
	case TypeSuspended:
		title = "账户已因欠费停用"
		summary = fmt.Sprintf("账单 %s 超过宽限期，新的请求会被拒绝。", str(m["bill_no"]))
	case TypeProvisionFailed:
		title = "开通失败"
		summary = fmt.Sprintf("任务 %s 失败。%s", str(m["provisioning_id"]), str(m["reason"]))
	case TypeForceReleased:
		title = "平台已释放你的资源"
		summary = fmt.Sprintf("平台已释放开通任务 %s 的资源，原因：%s。订单不自动退款，如有疑问请联系客服。", str(m["provisioning_id"]), str(m["reason"]))
	case TypeBillIssued:
		title = "账单已生成"
		summary = fmt.Sprintf("账单 %s 已出账。", str(m["bill_no"]))
	case TypeRestored:
		title = "账户已恢复"
		summary = fmt.Sprintf("账单 %s 结清后，账户已从欠费状态恢复。", str(m["bill_no"]))
	case TypeRecharge:
		title = "充值已到账"
		amount := str(m["amount"])
		if amount != "" {
			summary = fmt.Sprintf("充值单 %s 已确认，金额 %s。", str(m["recharge_no"]), amount)
		} else {
			summary = fmt.Sprintf("充值单 %s 已确认。", str(m["recharge_no"]))
		}
	case TypeKYC:
		if str(m["decision"]) == "reject" {
			title = "认证未通过"
			summary = fmt.Sprintf("认证申请已驳回。%s", str(m["reason"]))
		} else {
			title = "认证已通过"
			summary = "认证申请已通过。"
		}
	case TypeInvite:
		title = "是否加入团队？"
		name := str(m["tenant_name"])
		if name == "" {
			name = "企业"
		}
		summary = fmt.Sprintf("「%s」邀请你加入。选「是」会成为该企业子账号，费用记在企业主账号；选「否」留在当前账号。", name)
	default:
		title = typ
		summary = strings.TrimSpace(string(payload))
	}
	summary = strings.TrimSpace(summary)
	if len(summary) > 240 {
		// The column holds 240 bytes at most; cut on a character boundary so a
		// Chinese sentence is never left with a broken last character.
		cut := 240
		for cut > 0 && !utf8.RuneStart(summary[cut]) {
			cut--
		}
		summary = summary[:cut]
	}
	return title, summary
}

func DetailLines(typ string, payload []byte) []string {
	var m map[string]any
	_ = json.Unmarshal(payload, &m)
	lines := make([]string, 0, 4)
	add := func(label, value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		lines = append(lines, label+"："+value)
	}
	switch typ {
	case TypeQuota:
		add("账期", str(m["period"]))
		add("已用", fmt.Sprintf("%d", num(m["used"])))
		add("上限", fmt.Sprintf("%d", num(m["limit"])))
		add("阈值", fmt.Sprintf("%d%%", num(m["pct"])))
	case TypeGrace, TypeSuspended, TypeBillIssued, TypeRestored:
		add("账单号", str(m["bill_no"]))
	case TypeRecharge:
		add("充值单号", str(m["recharge_no"]))
		add("金额", str(m["amount"]))
	case TypeProvisionFailed:
		add("开通任务", str(m["provisioning_id"]))
		add("订单号", str(m["order_no"]))
		add("失败原因", str(m["reason"]))
	case TypeForceReleased:
		add("开通任务", str(m["provisioning_id"]))
		add("订单号", str(m["order_no"]))
		add("释放原因", str(m["reason"]))
	case TypeKYC:
		if str(m["decision"]) == "reject" {
			add("结果", "驳回")
			add("原因", str(m["reason"]))
		} else {
			add("结果", "通过")
		}
	case TypeInvite:
		add("企业", str(m["tenant_name"]))
	}
	return lines
}

func NoticeText(typ string, payload []byte) (subject, body string) {
	title, summary := Present(typ, payload)
	body = summary + "\n\n此邮件只通知账户事件。"
	if typ == TypeInvite {
		body = summary + "\n\n请登录后在通知里选择是否加入。\n\n此邮件只通知账户事件。"
	}
	return title, body
}

func InviteID(payload []byte) int64 {
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		return 0
	}
	switch n := m["invite_id"].(type) {
	case float64:
		if n > 0 {
			return int64(n)
		}
	}
	return 0
}

func num(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func classifyDelivery(attempt, max int, sendErr error) string {
	if sendErr == nil {
		return "sent"
	}
	if attempt >= max {
		return "dead"
	}
	return "failed"
}

func clipErr(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}
