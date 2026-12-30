package controlplane

import (
	"encoding/json"
	"testing"

	"token_system/internal/store"
)

func TestValidChineseID(t *testing.T) {
	if !validChineseID("110101199003077774") || !validChineseID("11010519491231002X") {
		t.Fatal("checksum should pass")
	}
	if validChineseID("110101199003077775") {
		t.Fatal("bad checksum should fail")
	}
	if validChineseID("11010119900307777") {
		t.Fatal("short id should fail")
	}
}

func TestCorporateAccount(t *testing.T) {
	name, bank, no, ok := normalizeCorporateAccount(" 上海示例公司 ", "工商银行上海分行", "6222 0000 1234-5678")
	if !ok || name != "上海示例公司" || bank != "工商银行上海分行" || no != "6222000012345678" {
		t.Fatalf("%q %q %q %v", name, bank, no, ok)
	}
	if _, _, _, ok := normalizeCorporateAccount("甲", "银行", "12345678"); ok {
		t.Fatal("one-character account name")
	}
	if _, _, _, ok := normalizeCorporateAccount("示例公司", "工商银行", "12ab5678"); ok {
		t.Fatal("letters in the account number")
	}
}

func TestShapeKYCPaymentHidesAmountFromApplicant(t *testing.T) {
	got := shapeKYCPayment(store.KYCPayment{
		ExpectedAmount: "1.37",
		AccountNo:      "6222000012345678",
		Status:         "awaiting_dispatch",
	}, false, false)
	if got.ExpectedAmount != "" || got.Dispatched {
		t.Fatalf("applicant saw %+v", got)
	}
	review := shapeKYCPayment(store.KYCPayment{
		ExpectedAmount: "1.37",
		AccountNo:      "6222000012345678",
		Status:         "pending",
	}, false, true)
	if review.ExpectedAmount != "1.37" || !review.Dispatched {
		t.Fatalf("reviewer lost the amount: %+v", review)
	}
	legacy := shapeKYCPayment(store.KYCPayment{
		ExpectedAmount: "0.37",
		Status:         "pending",
	}, true, false)
	if legacy.ExpectedAmount != "0.37" || !legacy.Dispatched {
		t.Fatalf("in-flight challenge should keep the amount the applicant already saw: %+v", legacy)
	}
}

func decodeKYCView(t *testing.T, view kycPortalView) map[string]any {
	t.Helper()
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestBuildKYCPortalViewSplitsSubjects(t *testing.T) {
	personal := &store.KYCRecord{ID: 1, Subject: "personal", Status: "reviewing", IDType: "身份证", IDMask: "****1234"}
	enterprise := &store.KYCRecord{ID: 2, Subject: "enterprise", Status: "verified", CompanyName: "示例公司"}
	got := decodeKYCView(t, buildKYCPortalView(*enterprise, true, personal, enterprise))
	if got["status"] != "verified" || got["subject"] != "enterprise" {
		t.Fatalf("latest record: %#v", got)
	}
	if got["personal_status"] != "reviewing" || got["enterprise_status"] != "verified" {
		t.Fatalf("subject status: %#v", got)
	}
	person, _ := got["personal"].(map[string]any)
	if person["status"] != "reviewing" {
		t.Fatalf("personal record: %#v", got["personal"])
	}
}

func TestBuildKYCPortalViewEnterpriseDoesNotPassPersonal(t *testing.T) {
	enterprise := &store.KYCRecord{ID: 9, Subject: "enterprise", Status: "verified", CompanyName: "示例公司"}
	got := decodeKYCView(t, buildKYCPortalView(*enterprise, true, nil, enterprise))
	if got["personal_status"] != "none" || got["enterprise_status"] != "verified" {
		t.Fatalf("personal must stay none: %#v", got)
	}
	if _, ok := got["personal"]; ok {
		t.Fatalf("missing personal record should be omitted: %#v", got)
	}
}

func TestBuildKYCPortalViewNoRows(t *testing.T) {
	got := decodeKYCView(t, buildKYCPortalView(store.KYCRecord{}, false, nil, nil))
	if len(got) != 3 || got["status"] != "none" || got["personal_status"] != "none" || got["enterprise_status"] != "none" {
		t.Fatalf("empty payload: %#v", got)
	}
}
