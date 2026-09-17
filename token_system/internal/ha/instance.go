package ha

import (
	"os"
	"strconv"
	"strings"
)

// InstanceID is stable enough for logs/metrics and must not be used as a session key.
// Gateways stay stateless; this only labels which replica handled a request.
func InstanceID(envKey string) string {
	if envKey == "" {
		envKey = "INSTANCE_ID"
	}
	if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
		return sanitizeID(v)
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "unknown"
	}
	return sanitizeID(host + "-" + strconv.Itoa(os.Getpid()))
}

func sanitizeID(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 64 {
		v = v[:64]
	}
	return v
}
