package observe

import (
	"encoding/json"
	"log"
	"strings"
	"time"
)

type AccessEvent struct {
	TS           string `json:"ts"`
	Event        string `json:"event"`
	RequestID    string `json:"request_id"`
	Instance     string `json:"instance,omitempty"`
	TenantID     int64  `json:"tenant,omitempty"`
	TokenPrefix  string `json:"token_prefix,omitempty"`
	Model        string `json:"model,omitempty"`
	Channel      string `json:"channel,omitempty"`
	Status       int    `json:"status"`
	LatencyMS    int64  `json:"latency"`
	Gate         string `json:"gate,omitempty"`
	InternalStep bool   `json:"internal_step,omitempty"`
	ParentID     string `json:"parent_request_id,omitempty"`
}

func WriteAccess(ev AccessEvent) {
	if ev.Event == "" {
		ev.Event = "access"
	}
	if ev.TS == "" {
		ev.TS = time.Now().UTC().Format(time.RFC3339Nano)
	}
	ev.TokenPrefix = RedactTokenPrefix(ev.TokenPrefix)
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	log.Print(string(b))
}

func RedactTokenPrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(prefix), "sk-") && len(prefix) > 16 {
		return prefix[:12]
	}
	if len(prefix) > 16 {
		return prefix[:12]
	}
	return prefix
}

func LooksLikeSecret(s string) bool {
	l := strings.ToLower(s)
	if strings.Contains(l, "authorization") || strings.Contains(l, "api_key") || strings.Contains(l, "credential") {
		return true
	}
	if strings.HasPrefix(l, "sk-") && len(s) > 20 {
		return true
	}
	return false
}
