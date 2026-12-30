package commerce

import (
	"errors"
	"net/http"
	"testing"
)

func TestRequestInvoiceRejectsClientAmount(t *testing.T) {
	if err := RejectClientInvoiceAmount("12.00"); !errors.Is(err, ErrInvoiceAmountMismatch) {
		t.Fatalf("got %v", err)
	}
	if err := RejectClientInvoiceAmount(""); err != nil {
		t.Fatal(err)
	}
	if err := RejectClientInvoiceAmount("  "); err != nil {
		t.Fatal(err)
	}
	status, code, _ := MapError(ErrInvoiceAmountMismatch)
	if status != http.StatusBadRequest || code != "INVOICE_AMOUNT_MISMATCH" {
		t.Fatalf("%d %s", status, code)
	}
}

func TestInvoiceKindAndTaxNo(t *testing.T) {
	kind, err := NormalizeInvoiceKind("")
	if err != nil || kind != InvoiceGeneral {
		t.Fatalf("empty kind = %s %v", kind, err)
	}
	kind, err = NormalizeInvoiceKind("special")
	if err != nil || kind != InvoiceSpecial {
		t.Fatalf("special = %s %v", kind, err)
	}
	if _, err := NormalizeInvoiceKind("personal"); err == nil {
		t.Fatal("unknown kind")
	}
	status, code, _ := MapError(ErrInvoiceKind)
	if status != http.StatusBadRequest || code != "INVOICE_KIND" {
		t.Fatalf("%d %s", status, code)
	}
	if specialProfileComplete(InvoiceProfile{Address: "路", Phone: "1", BankName: "行", BankAccount: "2"}) != true {
		t.Fatal("complete profile")
	}
	if specialProfileComplete(InvoiceProfile{Address: "路"}) {
		t.Fatal("partial profile")
	}
	status, code, _ = MapError(ErrInvoiceSpecialProfile)
	if status != http.StatusBadRequest || code != "INVOICE_SPECIAL_PROFILE" {
		t.Fatalf("special %d %s", status, code)
	}
	if got := usableTaxNo("**************AB12", "91310000MA1FL2XW30"); got != "91310000MA1FL2XW30" {
		t.Fatalf("masked tax number was kept: %s", got)
	}
	if got := usableTaxNo("91310000MA1FL2XW30", "other"); got != "91310000MA1FL2XW30" {
		t.Fatalf("existing tax number replaced: %s", got)
	}
	if got := usableTaxNo("", ""); got != "" {
		t.Fatalf("empty should stay empty, got %s", got)
	}
}

func TestRequestInvoicePersonalDeny(t *testing.T) {
	if err := CheckInvoiceTenantKind(TenantKindPersonal, true); !errors.Is(err, ErrInvoicePersonalDenied) {
		t.Fatalf("got %v", err)
	}
	if err := CheckInvoiceTenantKind(TenantKindPersonal, false); !errors.Is(err, ErrInvoicePersonalDenied) {
		t.Fatalf("got %v", err)
	}
	if err := CheckInvoiceTenantKind(TenantKindEnterprise, false); !errors.Is(err, ErrInvoiceKYCRequired) {
		t.Fatalf("got %v", err)
	}
	if err := CheckInvoiceTenantKind(TenantKindEnterprise, true); err != nil {
		t.Fatal(err)
	}
	status, code, _ := MapError(ErrInvoicePersonalDenied)
	if status != http.StatusForbidden || code != "INVOICE_PERSONAL_DENIED" {
		t.Fatalf("%d %s", status, code)
	}
	status, code, _ = MapError(ErrInvoiceKYCRequired)
	if status != http.StatusForbidden || code != "KYC_REQUIRED" {
		t.Fatalf("kyc %d %s", status, code)
	}
}
