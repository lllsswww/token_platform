package observe

import (
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// RequestID reuses an incoming X-Request-Id when it is a safe token, otherwise mints one.
// Professional token factories keep the caller's correlation id through the gateway.
func RequestID(incoming string) string {
	id := strings.TrimSpace(incoming)
	if validRequestID(id) {
		return id
	}
	return uuid.NewString()
}

func validRequestID(id string) bool {
	n := len(id)
	if n < 8 || n > 128 {
		return false
	}
	for _, r := range id {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}
