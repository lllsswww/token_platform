package httperr

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

const (
	CodeModelNotFound            = "MODEL_NOT_FOUND"
	CodeInvalidRequest           = "INVALID_REQUEST"
	CodeBadGateway               = "BAD_GATEWAY"
	CodeGatewayTimeout           = "GATEWAY_TIMEOUT"
	CodeServiceUnavailable       = "SERVICE_UNAVAILABLE"
	CodeTokenInvalid             = "TOKEN_INVALID"
	CodeTokenExpired             = "TOKEN_EXPIRED"
	CodeTokenRevoked             = "TOKEN_REVOKED"
	CodeTokenFrozen              = "TOKEN_FROZEN"
	CodePasswordChangeRequired   = "PASSWORD_CHANGE_REQUIRED"
	CodeTokenPendingLimit        = "TOKEN_PENDING_LIMIT"
	CodeTenantInactive           = "TENANT_INACTIVE"
	CodeIPNotAllowed             = "IP_NOT_ALLOWED"
	CodeBlacklisted              = "BLACKLISTED"
	CodeRateLimited              = "RATE_LIMITED"
	CodeQuotaExceeded            = "QUOTA_EXCEEDED"
	CodeInsufficientBalance      = "INSUFFICIENT_BALANCE"
	CodeCreditLimitExceeded      = "CREDIT_LIMIT_EXCEEDED"
	CodePriceUnavailable         = "PRICE_UNAVAILABLE"
	CodeBillingUnavailable       = "BILLING_UNAVAILABLE"
	CodeOrderPaymentRequired     = "ORDER_PAYMENT_REQUIRED"
	CodeOrderStatusInvalid       = "ORDER_STATUS_INVALID"
	CodeAgentStepLimited         = "AGENT_STEP_LIMITED"
	CodeKnowledgeBaseUnavailable = "KNOWLEDGE_BASE_UNAVAILABLE"
	CodeBundleBindingViolation   = "BUNDLE_BINDING_VIOLATION"
	CodeInsufficientInventory    = "INSUFFICIENT_RESOURCE_INVENTORY"
	CodeInventoryUnreported      = "INVENTORY_UNREPORTED"
	CodeInventoryStale           = "INVENTORY_STALE"
	CodeNoJointCluster           = "NO_JOINT_CLUSTER"
	CodeAnchorClusterShort       = "ANCHOR_CLUSTER_SHORT"
	CodeSKUOffShelf              = "SKU_OFF_SHELF"
	CodeDeliveryNotReady         = "DELIVERY_NOT_READY"
	CodeSKUPriceMissing          = "SKU_PRICE_MISSING"
	CodeBudgetExceeded           = "BUDGET_EXCEEDED"
	CodeModelNotAuthorized       = "MODEL_NOT_AUTHORIZED"
	CodeValidationError          = "VALIDATION_ERROR"
	CodeModelOffline             = "MODEL_OFFLINE"
	CodeContentBlocked           = "CONTENT_BLOCKED"
	CodeContentRisky             = "CONTENT_RISKY"
	CodeOutputBlocked            = "OUTPUT_BLOCKED"
	CodePaymentSignInvalid       = "PAYMENT_SIGN_INVALID"
	CodePaymentIdempotentReplay  = "PAYMENT_IDEMPOTENT_REPLAY"
	CodeRefundNotAllowed         = "REFUND_NOT_ALLOWED"
)

type Body struct {
	Error ErrorBody `json:"error"`
}

type ErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

func Abort(c *gin.Context, status int, code, message, requestID string) {
	if requestID != "" {
		c.Header("X-Request-Id", requestID)
	}
	c.AbortWithStatusJSON(status, Body{
		Error: ErrorBody{Code: code, Message: message, RequestID: requestID},
	})
}

func Write(c *gin.Context, status int, code, message, requestID string) {
	if requestID != "" {
		c.Header("X-Request-Id", requestID)
	}
	c.JSON(status, Body{
		Error: ErrorBody{Code: code, Message: message, RequestID: requestID},
	})
}

func ModelNotFound(c *gin.Context, requestID string) {
	Abort(c, http.StatusNotFound, CodeModelNotFound, "model not found or has no enabled mapping", requestID)
}

func InvalidRequest(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "invalid request"
	}
	Abort(c, http.StatusBadRequest, CodeInvalidRequest, message, requestID)
}

func TokenInvalid(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodeTokenInvalid, "missing or invalid api key", requestID)
}

func TokenExpired(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodeTokenExpired, "api key expired", requestID)
}

func TokenRevoked(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodeTokenRevoked, "api key revoked", requestID)
}

func TokenFrozen(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodeTokenFrozen, "api key is frozen", requestID)
}

func PasswordChangeRequired(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodePasswordChangeRequired, "password change required", requestID)
}

func TokenPendingLimit(c *gin.Context, requestID string) {
	Abort(c, http.StatusUnauthorized, CodeTokenPendingLimit, "pending api key is not allowed to call", requestID)
}

func TenantInactive(c *gin.Context, requestID string) {
	TenantInactiveMsg(c, requestID, "tenant is suspended")
}

func TenantInactiveMsg(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "tenant is suspended"
	}
	Abort(c, http.StatusUnauthorized, CodeTenantInactive, message, requestID)
}

func IPNotAllowed(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeIPNotAllowed, "client ip is not in the token allow list", requestID)
}

func Blacklisted(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeBlacklisted, "token, prefix, or client ip is blacklisted", requestID)
}

func RateLimited(c *gin.Context, requestID string, retryAfter int) {
	if retryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(retryAfter))
	}
	Abort(c, http.StatusTooManyRequests, CodeRateLimited, "rate limit exceeded", requestID)
}

func QuotaExceeded(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeQuotaExceeded, "quota exceeded for this period", requestID)
}

func ServiceUnavailable(c *gin.Context, requestID string) {
	Abort(c, http.StatusServiceUnavailable, CodeServiceUnavailable, "no healthy upstream channel", requestID)
}

func InsufficientBalance(c *gin.Context, requestID string) {
	Abort(c, http.StatusPaymentRequired, CodeInsufficientBalance, "insufficient account balance", requestID)
}

func CreditLimitExceeded(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeCreditLimitExceeded, "postpay credit limit exceeded", requestID)
}

func PriceUnavailable(c *gin.Context, requestID string) {
	Abort(c, http.StatusServiceUnavailable, CodePriceUnavailable, "no published price for this model", requestID)
}

func BillingUnavailable(c *gin.Context, requestID string) {
	Abort(c, http.StatusServiceUnavailable, CodeBillingUnavailable, "billing service unavailable", requestID)
}

func OrderPaymentRequired(c *gin.Context, requestID string) {
	Abort(c, http.StatusPaymentRequired, CodeOrderPaymentRequired, "order is not paid", requestID)
}

func OrderStatusInvalid(c *gin.Context, requestID string) {
	Abort(c, http.StatusBadRequest, CodeOrderStatusInvalid, "order status does not allow this operation", requestID)
}

func AgentStepLimited(c *gin.Context, requestID string) {
	Abort(c, http.StatusTooManyRequests, CodeAgentStepLimited, "agent exceeded max_steps", requestID)
}

func KnowledgeBaseUnavailable(c *gin.Context, requestID string) {
	Abort(c, http.StatusServiceUnavailable, CodeKnowledgeBaseUnavailable, "knowledge base is not ready", requestID)
}

func BundleBindingViolation(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "bundle binding rule not satisfied"
	}
	Abort(c, http.StatusBadRequest, CodeBundleBindingViolation, message, requestID)
}

func InsufficientInventory(c *gin.Context, requestID string) {
	Abort(c, http.StatusBadRequest, CodeInsufficientInventory, "resource inventory is insufficient", requestID)
}

func SKUOffShelf(c *gin.Context, requestID string) {
	Abort(c, http.StatusBadRequest, CodeSKUOffShelf, "sku is off sale", requestID)
}

func DeliveryNotReady(c *gin.Context, requestID string) {
	Abort(c, http.StatusBadRequest, CodeDeliveryNotReady, "sku delivery is not ready", requestID)
}

func BudgetExceeded(c *gin.Context, requestID string) {
	Abort(c, http.StatusPaymentRequired, CodeBudgetExceeded, "spend budget exceeded for this period", requestID)
}

func ModelNotAuthorized(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeModelNotAuthorized, "model is not in the tenant allow list", requestID)
}

func ValidationError(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "request failed validation"
	}
	Abort(c, http.StatusUnprocessableEntity, CodeValidationError, message, requestID)
}

func ModelOffline(c *gin.Context, requestID string) {
	Abort(c, http.StatusForbidden, CodeModelOffline, "model is offline", requestID)
}

func ContentBlocked(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "request blocked by content safety"
	}
	Abort(c, http.StatusForbidden, CodeContentBlocked, message, requestID)
}

func ContentRisky(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "request rejected as risky content"
	}
	Abort(c, http.StatusForbidden, CodeContentRisky, message, requestID)
}

func OutputBlocked(c *gin.Context, requestID, message string) {
	if message == "" {
		message = "response blocked by content safety"
	}
	Abort(c, http.StatusForbidden, CodeOutputBlocked, message, requestID)
}
