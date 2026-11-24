package catalog

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"token_system/internal/httperr"
)

var (
	ErrBindingViolation = errors.New("bundle binding rule not satisfied")
	ErrInventory        = errors.New("insufficient resource inventory")

	// ErrAnchorShort is an additional purchase the original cluster cannot
	// sell. The sentence does not name the cluster, and nothing in this error
	// path may pick a different one.
	ErrAnchorShort      = fmt.Errorf("%w: 原集群资源不足", ErrInventory)
	ErrOffShelf         = errors.New("sku is off sale")
	ErrNotDeliveryReady = errors.New("sku delivery is not ready")
	ErrNotFound         = errors.New("not found")
	ErrInvalid          = errors.New("invalid request")
	ErrJobStatus        = errors.New("provisioning job cannot be retried")
	ErrInUse            = errors.New("sku is still referenced")
	ErrAlreadyReleased  = errors.New("instance already released")
	ErrPriceMissing     = errors.New("subscription sku has no price in force")

	// ErrProvisioningBusy is the lock-timeout cause inside ErrJobStatus: another
	// request is running this provisioning job right now.
	ErrProvisioningBusy = errors.New("provisioning is already running")

	// Force release (platform only, see force_release.go).
	ErrForceReleaseActive     = errors.New("force release refused: the job is active")
	ErrForceReleaseInProgress = errors.New("force release refused: the job is still running")
	ErrForceReleaseProvider   = errors.New("force release stopped: a resource could not be released")
	ErrForceReleased          = errors.New("job was force-released by the platform")
)

const (
	// Codes of the force release errors, as sent to the client.
	CodeForceReleaseNotAllowed = "FORCE_RELEASE_NOT_ALLOWED"
	CodeForceReleaseInProgress = "FORCE_RELEASE_IN_PROGRESS"
	CodeForceReleaseProvider   = "FORCE_RELEASE_PROVIDER_FAILED"
	CodeJobForceReleased       = "JOB_FORCE_RELEASED"
)

// inventoryText drops the English sentinel in front of the Chinese sentence the
// report-mode errors carry.
func inventoryText(err error) string {
	return strings.TrimPrefix(err.Error(), ErrInventory.Error()+": ")
}

// forceText drops the English sentinel in front of the Chinese sentence the
// force release errors carry.
func forceText(err, sentinel error) string {
	return strings.TrimPrefix(err.Error(), sentinel.Error()+": ")
}

func MapError(err error) (int, string, string) {
	switch {
	case err == nil:
		return 200, "", ""
	case errors.Is(err, ErrBindingViolation):
		return http.StatusBadRequest, httperr.CodeBundleBindingViolation, err.Error()
	case errors.Is(err, ErrAnchorShort):
		return http.StatusBadRequest, httperr.CodeAnchorClusterShort, inventoryText(err)
	case errors.Is(err, ErrNoJointCluster):
		return http.StatusBadRequest, httperr.CodeNoJointCluster, inventoryText(err)
	case errors.Is(err, ErrInventoryUnreported):
		return http.StatusBadRequest, httperr.CodeInventoryUnreported, inventoryText(err)
	case errors.Is(err, ErrInventoryStale):
		return http.StatusBadRequest, httperr.CodeInventoryStale, inventoryText(err)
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
	case errors.Is(err, sql.ErrNoRows):
		// A lookup by id that found nothing is a 404, not a server fault.
		return http.StatusNotFound, "NOT_FOUND", "not found"
	case errors.Is(err, ErrForceReleaseActive):
		return http.StatusConflict, CodeForceReleaseNotAllowed, forceText(err, ErrForceReleaseActive)
	case errors.Is(err, ErrForceReleaseInProgress):
		return http.StatusConflict, CodeForceReleaseInProgress, forceText(err, ErrForceReleaseInProgress)
	case errors.Is(err, ErrForceReleaseProvider):
		return http.StatusBadGateway, CodeForceReleaseProvider, forceText(err, ErrForceReleaseProvider)
	case errors.Is(err, ErrForceReleased):
		return http.StatusConflict, CodeJobForceReleased, forceText(err, ErrForceReleased)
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
