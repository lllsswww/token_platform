package catalog

import (
	"errors"
	"net/http"
	"strings"

	"token_system/internal/httperr"
)

var (
	ErrBindingViolation = errors.New("bundle binding rule not satisfied")
	ErrInventory        = errors.New("insufficient resource inventory")
	ErrOffShelf         = errors.New("sku is off sale")
	ErrNotDeliveryReady = errors.New("sku delivery is not ready")
	ErrNotFound         = errors.New("not found")
	ErrInvalid          = errors.New("invalid request")
	ErrJobStatus        = errors.New("provisioning job cannot be retried")
	ErrInUse            = errors.New("sku is still referenced")
	ErrAlreadyReleased  = errors.New("instance already released")
	ErrPriceMissing     = errors.New("subscription sku has no price in force")
)

func MapError(err error) (int, string, string) {
	switch {
	case err == nil:
		return 200, "", ""
	case errors.Is(err, ErrBindingViolation):
		return http.StatusBadRequest, httperr.CodeBundleBindingViolation, err.Error()
	case errors.Is(err, ErrInventory):
		return http.StatusBadRequest, httperr.CodeInsufficientInventory, err.Error()
	case errors.Is(err, ErrOffShelf):
		return http.StatusBadRequest, httperr.CodeSKUOffShelf, err.Error()
	case errors.Is(err, ErrNotDeliveryReady):
		return http.StatusBadRequest, httperr.CodeDeliveryNotReady, err.Error()
	case errors.Is(err, ErrPriceMissing):
		// The wrapped text is already a full Chinese sentence; drop the English sentinel in front of it.
		return http.StatusBadRequest, httperr.CodeSKUPriceMissing, strings.TrimPrefix(err.Error(), ErrPriceMissing.Error()+": ")
	case errors.Is(err, ErrNotFound):
		return http.StatusNotFound, "NOT_FOUND", err.Error()
	case errors.Is(err, ErrAlreadyReleased):
		return http.StatusConflict, "ALREADY_RELEASED", err.Error()
	case errors.Is(err, ErrJobStatus), errors.Is(err, ErrInvalid):
		return http.StatusBadRequest, "INVALID_REQUEST", err.Error()
	case errors.Is(err, ErrInUse):
		return http.StatusConflict, "SKU_IN_USE", err.Error()
	default:
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "not found") {
			return http.StatusNotFound, "NOT_FOUND", "not found"
		}
		return http.StatusInternalServerError, "INTERNAL", msg
	}
}
