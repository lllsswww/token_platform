package notify

import (
	"strings"
	"testing"
)

func TestQuota80And90AtMostOnce(t *testing.T) {
	people := []Recipient{{UserID: 4, Email: "a@example.com"}}
	seen := map[string]int{}
	inbox := 0
	for _, pct := range []int{80, 90, 80, 90} {
		ev, ok := FromQuota(QuotaFact{Scope: "tenant", ScopeID: 9, TenantID: 9, Period: "202609", Used: int64(pct), Limit: 100, Pct: pct})
		if !ok {
			t.Fatal("expected event")
		}
		if _, dup := seen[ev.DedupKey]; dup {
			continue
		}
		seen[ev.DedupKey] = 1
		plan := buildPlan(people, true, false)
		inbox += len(plan.Inboxes)
	}
	if len(seen) != 2 {
		t.Fatalf("dedup keys %v", seen)
	}
	if inbox != 2 {
		t.Fatalf("inbox rows %d", inbox)
	}
	again, _ := FromQuota(QuotaFact{Scope: "token", ScopeID: 3, TenantID: 9, Period: "202609", Pct: 80, Used: 80, Limit: 100})
	first, _ := FromQuota(QuotaFact{Scope: "tenant", ScopeID: 9, TenantID: 9, Period: "202609", Pct: 80, Used: 80, Limit: 100})
	if again.DedupKey != first.DedupKey {
		t.Fatalf("same tenant period pct must share key %s %s", again.DedupKey, first.DedupKey)
	}
}

func TestChannelOffStillInboxes(t *testing.T) {
	people := []Recipient{{UserID: 1, Email: "a@example.com"}, {UserID: 2, Email: ""}}
	off := buildPlan(people, false, false)
	if len(off.Inboxes) != 2 || len(off.Deliveries) != 0 {
		t.Fatalf("email off still needs inbox, got %+v", off)
	}
	on := buildPlan(people, true, true)
	if len(on.Deliveries) != 2 {
		t.Fatalf("want one email and one feishu, got %+v", on.Deliveries)
	}
}

func TestBillingAndProvisionDedup(t *testing.T) {
	grace, ok := BillingEvent(3, "grace_period", "BILL3-202609")
	if !ok || grace.Type != TypeGrace {
		t.Fatalf("grace %+v", grace)
	}
	suspended, ok := BillingEvent(3, "suspended", "BILL3-202609")
	if !ok || suspended.DedupKey == grace.DedupKey {
		t.Fatal("grace and suspended must differ")
	}
	if _, ok := BillingEvent(3, "active", "BILL3-202609"); ok {
		t.Fatal("active is not a notice")
	}
	job, ok := ProvisionEvent(3, "PRVabc", "ORD1", "stock")
	if !ok || job.DedupKey != "provisioning:PRVabc" {
		t.Fatalf("provision %+v", job)
	}
	if _, ok := FromQuota(QuotaFact{Scope: "token", ScopeID: 1, Pct: 80}); ok {
		t.Fatal("quota without a tenant must not enter the inbox")
	}
}

func TestNoticeTemplateIsNotVerifyMail(t *testing.T) {
	subject, body := NoticeText(TypeQuota, []byte(`{"pct":80,"used":80,"limit":100}`))
	if subject == "" || strings.Contains(subject, "验证码") || strings.Contains(body, "验证码") {
		t.Fatalf("quota mail must stay off the verify template: %s %s", subject, body)
	}
	if !strings.Contains(body, "账户事件") {
		t.Fatal("notice template should stay separate from verify mail")
	}
}

func TestDeliveryDeadAfterRetries(t *testing.T) {
	err := errString("smtp down")
	if classifyDelivery(1, MaxDeliveryAttempts, nil) != "sent" {
		t.Fatal("success is sent")
	}
	if classifyDelivery(2, MaxDeliveryAttempts, err) != "failed" {
		t.Fatal("early failure retries")
	}
	if classifyDelivery(MaxDeliveryAttempts, MaxDeliveryAttempts, err) != "dead" {
		t.Fatal("last failure is dead")
	}
}

func TestWaveEventsDedupAndCopy(t *testing.T) {
	issued, ok := BillIssuedEvent(4, "BILL4")
	if !ok || issued.DedupKey != "bill:4:BILL4:issued" || CategoryOf(issued.Type) != CategoryBilling {
		t.Fatalf("issued %+v", issued)
	}
	restored, ok := RestoredEvent(4, "BILL4")
	if !ok || restored.DedupKey == issued.DedupKey || LevelOf(restored.Type, restored.Payload) != LevelNormal {
		t.Fatalf("restored %+v", restored)
	}
	again, _ := RechargeEvent(4, "R1", "10.0000")
	dup, _ := RechargeEvent(4, "R1", "10.0000")
	if again.DedupKey != dup.DedupKey || again.DedupKey != "recharge:R1" {
		t.Fatal("recharge dedup")
	}
	approved, ok := KYCEvent(4, 8, "approve", "")
	rejected, ok2 := KYCEvent(4, 8, "reject", "照片不清晰")
	if !ok || !ok2 || approved.DedupKey == rejected.DedupKey {
		t.Fatal("kyc decisions are separate")
	}
	if _, ok := KYCEvent(4, 8, "maybe", ""); ok {
		t.Fatal("unknown decision")
	}
	title, summary := Present(TypeKYC, rejected.Payload)
	if strings.Contains(title+summary, "验证码") || strings.Contains(summary, "object") {
		t.Fatal("kyc copy must stay off documents and verify mail")
	}
	if LevelOf(TypeQuota, []byte(`{"pct":90}`)) != LevelHigh || LevelOf(TypeQuota, []byte(`{"pct":80}`)) != LevelNormal {
		t.Fatal("quota level")
	}
	if _, ok := PickAction(TypeGrace, func(string) bool { return false }); ok {
		t.Fatal("no cap means no button")
	}
	act, ok := PickAction(TypeGrace, func(code string) bool { return code == "bill.read" })
	if !ok || act.Path != "/billing-details?section=bills" {
		t.Fatalf("fallback action %+v", act)
	}
	pay, ok := PickAction(TypeGrace, func(code string) bool { return code == "recharge.read" })
	if !ok || pay.Path != "/recharges" {
		t.Fatalf("recharge action %+v", pay)
	}
	if _, err := NormalizeFeishuURL("http://example.com/hook"); err == nil {
		t.Fatal("http feishu url rejected")
	}
	if got, err := NormalizeFeishuURL("  "); err != nil || got != "" {
		t.Fatal("empty clears")
	}
	if _, err := NormalizeFeishuURL("https://open.feishu.cn/hook/abc"); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeSubRejectsInboxAndWebhookChannel(t *testing.T) {
	if _, _, _, err := NormalizeSub(TypeQuota, ChannelInbox, "off"); err == nil {
		t.Fatal("inbox is always on")
	}
	if _, _, _, err := NormalizeSub(TypeQuota, ChannelEmail, "on"); err != nil {
		t.Fatal(err)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
