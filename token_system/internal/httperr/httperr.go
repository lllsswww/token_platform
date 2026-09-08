package httperr

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

const (
	CodeModelNotFound  = "MODEL_NOT_FOUND"
	CodeBadGateway     = "BAD_GATEWAY"
	CodeGatewayTimeout = "GATEWAY_TIMEOUT"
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
