package commerce

import (
	"errors"
	"net/http"
	"strings"

	"token_system/internal/billing"
	"token_system/internal/catalog"
	"token_system/internal/httperr"
)

var (
	ErrInvalidAmount           = errors.New("invalid amount")
	ErrTenantRequired          = errors.New("tenant_id is required")
	ErrOrderStatusInvalid      = errors.New("order status does not allow this operation")
	ErrOrderPaymentRequired    = errors.New("order is not paid")
	ErrRechargeStatusInvalid   = errors.New("recharge status does not allow this operation")
	ErrIdempotencyConflict     = errors.New("idempotency key reused with a different request")
	ErrNotFound                = errors.New("not found")
	ErrBillAlreadyBilled       = errors.New("billed amount is immutable")
	ErrBillNotBilled           = errors.New("bill is not in billed status")
	ErrBillPaymentRequired     = errors.New("postpay bill requires a settled payment")
	ErrCallbackUnsupported     = errors.New("manual psp does not accept callbacks")
	ErrPaymentSignInvalid      = errors.New("payment signature invalid")
	ErrPaymentIdempotentReplay = errors.New("payment already processed")
	ErrRefundNotAllowed        = errors.New("refund is not allowed for this payment")
	ErrAmountExceedsUnverified = errors.New("amount exceeds unverified tenant limit")
	ErrPaymentNotPaid          = errors.New("payment is not paid")
	ErrInvalidPeriod           = errors.New("invalid billing period")
	ErrAdjustmentExceedsBill   = errors.New("adjustment exceeds the remaining bill amount")
	ErrInvoiceAmountMismatch   = errors.New("invoice amount must come from bills")
	ErrInvoicePersonalDenied   = errors.New("personal tenant cannot request enterprise invoice")
	ErrInvoiceKYCRequired      = errors.New("kyc required")
	ErrInvoiceTaxRequired      = errors.New("invoice tax_no is required")
	ErrInvoiceKind             = errors.New("invoice kind must be general or special")
	ErrInvoiceSpecialProfile   = errors.New("special invoice requires address, phone, bank name and bank account")
	ErrBillAlreadyInvoiced     = errors.New("bill already invoiced")
	ErrInvoiceStatusInvalid    = errors.New("invoice status does not allow this operation")
	ErrReconTicketNotMatched   = errors.New("recon ticket can only close when bill is matched")
	ErrPeriodNotClosed         = errors.New("billing period is still open; formal bills issue after period close")
)

func MapError(err error) (int, string, string) {
	switch {
	case err == nil:
		return 200, "", ""
	case errors.Is(err, ErrOrderPaymentRequired):
		return http.StatusPaymentRequired, httperr.CodeOrderPaymentRequired, err.Error()
	case errors.Is(err, billing.ErrInsufficientBalance):
		return http.StatusPaymentRequired, httperr.CodeInsufficientBalance, err.Error()
	case errors.Is(err, ErrOrderStatusInvalid), errors.Is(err, ErrRechargeStatusInvalid):
		return http.StatusBadRequest, httperr.CodeOrderStatusInvalid, err.Error()
	case errors.Is(err, catalog.ErrBindingViolation):
		return http.StatusBadRequest, httperr.CodeBundleBindingViolation, err.Error()
	case errors.Is(err, catalog.ErrAnchorShort), errors.Is(err, catalog.ErrNoJointCluster), errors.Is(err, catalog.ErrInventoryUnreported), errors.Is(err, catalog.ErrInventoryStale):
		status, code, msg := catalog.MapError(err)
		return status, code, msg
	case errors.Is(err, catalog.ErrInventory):
		return http.StatusBadRequest, httperr.CodeInsufficientInventory, err.Error()
	case errors.Is(err, catalog.ErrOffShelf):
		return http.StatusBadRequest, httperr.CodeSKUOffShelf, err.Error()
	case errors.Is(err, catalog.ErrNotDeliveryReady):
		return http.StatusBadRequest, httperr.CodeDeliveryNotReady, err.Error()
	case errors.Is(err, catalog.ErrInvalid):
		return http.StatusBadRequest, "INVALID_REQUEST", err.Error()
	case errors.Is(err, ErrInvoiceAmountMismatch):
		return http.StatusBadRequest, "INVOICE_AMOUNT_MISMATCH", err.Error()
	case errors.Is(err, ErrInvoiceKYCRequired):
		return http.StatusForbidden, "KYC_REQUIRED", err.Error()
	case errors.Is(err, ErrInvoicePersonalDenied):
		return http.StatusForbidden, "INVOICE_PERSONAL_DENIED", err.Error()
	case errors.Is(err, ErrInvoiceKind):
		return http.StatusBadRequest, "INVOICE_KIND", err.Error()
	case errors.Is(err, ErrInvoiceSpecialProfile):
		return http.StatusBadRequest, "INVOICE_SPECIAL_PROFILE", err.Error()
	case errors.Is(err, ErrPeriodNotClosed):
		return http.StatusConflict, "PERIOD_NOT_CLOSED", err.Error()
	case errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrTenantRequired), errors.Is(err, ErrInvalidPeriod), errors.Is(err, ErrBillNotBilled), errors.Is(err, ErrBillPaymentRequired), errors.Is(err, ErrAmountExceedsUnverified), errors.Is(err, ErrPaymentNotPaid), errors.Is(err, ErrAdjustmentExceedsBill), errors.Is(err, ErrInvoiceTaxRequired), errors.Is(err, ErrInvoiceStatusInvalid), errors.Is(err, ErrReconTicketNotMatched):
		return http.StatusBadRequest, "INVALID_REQUEST", err.Error()
	case errors.Is(err, ErrIdempotencyConflict):
		return http.StatusConflict, "IDEMPOTENCY_CONFLICT", err.Error()
	case errors.Is(err, ErrBillAlreadyBilled):
		return http.StatusConflict, "BILL_IMMUTABLE", err.Error()
	case errors.Is(err, ErrBillAlreadyInvoiced):
		return http.StatusConflict, "BILL_ALREADY_INVOICED", err.Error()
	case errors.Is(err, ErrPaymentIdempotentReplay):
		return http.StatusConflict, httperr.CodePaymentIdempotentReplay, err.Error()
	case errors.Is(err, ErrRefundNotAllowed):
		return http.StatusConflict, httperr.CodeRefundNotAllowed, err.Error()
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, "NOT_FOUND", err.Error()
	case errors.Is(err, ErrCallbackUnsupported):
		return http.StatusNotImplemented, "CALLBACK_UNSUPPORTED", err.Error()
	case errors.Is(err, ErrPaymentSignInvalid):
		return http.StatusBadRequest, httperr.CodePaymentSignInvalid, err.Error()
	default:
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "not found") {
			return http.StatusNotFound, "NOT_FOUND", "not found"
		}
		return http.StatusInternalServerError, "INTERNAL", msg
	}
}
