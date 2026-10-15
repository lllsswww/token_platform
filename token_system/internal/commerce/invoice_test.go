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
