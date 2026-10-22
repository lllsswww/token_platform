package commerce

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestInvoiceAfterAdjustment(t *testing.T) {
	total := decimal.RequireFromString("10")
	if invoiceAfterAdjustment(total, decimal.Zero) != InvoiceIssued {
		t.Fatal("no credit stays issued")
	}
	if invoiceAfterAdjustment(total, decimal.RequireFromString("4")) != InvoicePartial {
		t.Fatal("partial")
	}
	if invoiceAfterAdjustment(total, total) != InvoiceRed {
		t.Fatal("full red")
	}
	if invoiceForStatus(BillBilled) != InvoiceNone || invoiceForStatus(BillUnbilled) != InvoiceNone {
		t.Fatal("generate bill leaves invoice_status none until e-invoice")
	}
}

func TestSplitAdjustmentKeepsGiftOffCash(t *testing.T) {
	cash, wallet := splitAdjustment(decimal.RequireFromString("5"), decimal.RequireFromString("2"), decimal.Zero)
	if !cash.Equal(decimal.RequireFromString("2")) || !wallet.Equal(decimal.RequireFromString("3")) {
		t.Fatalf("cash=%s wallet=%s", cash, wallet)
	}
	cash, wallet = splitAdjustment(decimal.RequireFromString("3"), decimal.RequireFromString("2"), decimal.RequireFromString("2"))
	if !cash.IsZero() || !wallet.Equal(decimal.RequireFromString("3")) {
		t.Fatalf("second credit cash=%s wallet=%s", cash, wallet)
	}
}

func TestNetDueAfterRedLetter(t *testing.T) {
	due := netDue(decimal.RequireFromString("10"), decimal.RequireFromString("4"))
	if !due.Equal(decimal.RequireFromString("6")) {
		t.Fatal(due)
	}
	if !netDue(decimal.RequireFromString("3"), decimal.RequireFromString("3")).IsZero() {
		t.Fatal("full red leaves nothing to collect")
	}
}

func TestBillCollectsUsesNetDue(t *testing.T) {
	eight := decimal.RequireFromString("8")
	if billCollects("postpay", eight, eight) {
		t.Fatal("a fully credited postpay bill is a statement")
	}
	if !billCollects("postpay", eight, decimal.RequireFromString("1")) {
		t.Fatal("remaining postpay balance is still collected")
	}
	if billCollects("prepaid", eight, decimal.Zero) || billCollects("postpay", decimal.Zero, decimal.Zero) {
		t.Fatal("prepaid and zero bills are statements")
	}
}

func TestFundsLayerDoesNotRewritePrepaid(t *testing.T) {
	if billNeedsCollection("prepaid", decimal.RequireFromString("8")) {
		t.Fatal("prepaid statement is not a receivable")
	}
	if !billNeedsCollection("postpay", decimal.RequireFromString("8")) {
		t.Fatal("postpay bill is collected")
	}
}
