package controlplane

import (
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"

	"token_system/internal/redact"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	headerRequestID = "X-Request-Id"
	ctxRequestID    = "cpRequestID"
	ctxErrCode      = "cpErrCode"

	// genericServerError is what the browser sees for every 5xx that did not
	// come with a deliberate, user-facing message.
	genericServerError = "服务暂时不可用，请稍后重试；如持续出现，请联系管理员并提供请求编号"
)

// Accept an upstream id only when it is short and made of safe characters.
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{7,63}$`)

// requestIDMiddleware must be the first middleware: every response, including
// recovered panics and CORS preflights, then carries X-Request-Id.
func requestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader(headerRequestID))
		if !requestIDPattern.MatchString(id) {
			id = uuid.NewString()
		}
		c.Set(ctxRequestID, id)
		c.Header(headerRequestID, id)
		c.Next()
	}
}

func requestID(c *gin.Context) string {
	if v, ok := c.Get(ctxRequestID); ok {
		if id, ok := v.(string); ok {
			return id
		}
	}
	return ""
}

// errPayload builds the error body: {"error": <string>, "code": <optional>, "request_id": <id>}.
// "error" stays a string so existing clients keep working.
// A 5xx is rewritten to a generic message unless the caller marked it deliberate;
// the original text goes to the log together with the request id.
func errPayload(c *gin.Context, status int, msg, code string, deliberate bool) gin.H {
	rid := requestID(c)
	if status >= http.StatusInternalServerError && !deliberate {
		log.Printf("controlplane %d request_id=%s %s %s code=%s: %s",
			status, rid, c.Request.Method, c.Request.URL.Path, code, msg)
		msg = genericServerError
		if code == "" {
			code = "INTERNAL_ERROR"
			if status != http.StatusInternalServerError {
				code = "SERVICE_UNAVAILABLE"
			}
		}
	}
	// Failure texts may carry cluster and node names after redact.DetailMark
	// (placement and allocation errors). A tenant session never gets that part.
	if ident, ok := identityFrom(c); ok {
		if _, scoped := ident.TenantScoped(); scoped {
			msg = redact.PublicText(msg)
		}
	}
	body := gin.H{"error": msg}
	if code != "" {
		body["code"] = code
		// The login record reads the code back; the response stays as it was.
		c.Set(ctxErrCode, code)
	}
	body["request_id"] = rid
	return body
}

// fail writes an error response. For status >= 500 the message is replaced by a
// generic one, so callers can keep passing err.Error().
func fail(c *gin.Context, status int, msg string) {
	c.JSON(status, errPayload(c, status, msg, "", false))
}

// failCode writes an error with a stable machine-readable code. The message is
// shown as written, even for 5xx: only use it for text meant for the user.
func failCode(c *gin.Context, status int, msg, code string) {
	c.JSON(status, errPayload(c, status, msg, code, true))
}

// failErrCode is like failCode but treats msg as possibly internal: 5xx messages
// are replaced while the code is kept.
func failErrCode(c *gin.Context, status int, msg, code string) {
	c.JSON(status, errPayload(c, status, msg, code, false))
}

func abortJSON(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, errPayload(c, status, msg, "", false))
}

func abortCode(c *gin.Context, status int, msg, code string) {
	c.AbortWithStatusJSON(status, errPayload(c, status, msg, code, true))
}

// recoverJSON turns a panic into the same JSON error body, with the request id.
func recoverJSON(c *gin.Context, recovered any) {
	c.AbortWithStatusJSON(http.StatusInternalServerError,
		errPayload(c, http.StatusInternalServerError, fmt.Sprint(recovered), "", false))
}
