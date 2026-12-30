package controlplane

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	ctxAuditBefore   = "cpAuditBefore"
	ctxAuditAfter    = "cpAuditAfter"
	ctxAuditReason   = "cpAuditReason"
	ctxAuditTenant   = "cpAuditTenant"
	ctxAuditSkip     = "cpAuditSkip"
	ctxAuditTargetID = "cpAuditTarget"
	// ctxAuditWantAfter asks a shared proxy helper to record its response as "after".
	ctxAuditWantAfter = "cpAuditWantAfter"

	// auditJSONMax caps one before/after document; larger ones are replaced by a stub.
	auditJSONMax = 32 << 10
)

// auditCapture lets a high-risk handler record the object before and after the
// change. The audit middleware runs after the handler, so it cannot see the old
// state itself. Nil values are ignored, so a handler may call it twice. Values
// are redacted before they are stored.
func auditCapture(c *gin.Context, before, after any) {
	if before != nil {
		c.Set(ctxAuditBefore, redactAuditJSON(before))
	}
	if after != nil {
		c.Set(ctxAuditAfter, redactAuditJSON(after))
	}
}

// auditTenant records the tenant an action affected when only the handler knows it.
func auditTenant(c *gin.Context, tenantID int64) {
	if tenantID > 0 {
		c.Set(ctxAuditTenant, tenantID)
	}
}

func auditCtxString(c *gin.Context, key string) string {
	if v, ok := c.Get(key); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// sensitiveAuditKey reports whether a JSON key must never reach the audit table.
func sensitiveAuditKey(key string) bool {
	k := strings.ToLower(key)
	for _, part := range []string{"password", "passwd", "secret", "credential", "authorization", "api_key", "apikey", "access_key", "private_key", "cookie", "code_hash"} {
		if strings.Contains(k, part) {
			return true
		}
	}
	if k == "token" || strings.HasSuffix(k, "_token") || k == "plain" || k == "plain_token" {
		return true
	}
	switch k {
	case "id_number", "legal_id_number", "credit_code", "bank_account_no":
		return true
	}
	return false
}

func redactAuditValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if sensitiveAuditKey(k) {
				t[k] = "***"
				continue
			}
			t[k] = redactAuditValue(val)
		}
		return t
	case []any:
		for i := range t {
			t[i] = redactAuditValue(t[i])
		}
		return t
	default:
		return v
	}
}

// redactAuditJSON turns v into redacted JSON text. It returns "" when v cannot
// be encoded and a small stub when the document is too large to keep.
func redactAuditJSON(v any) string {
	var raw []byte
	switch t := v.(type) {
	case json.RawMessage:
		raw = t
	case []byte:
		raw = t
	case string:
		raw = []byte(t)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		raw = b
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return ""
	}
	out, err := json.Marshal(redactAuditValue(doc))
	if err != nil {
		return ""
	}
	if len(out) > auditJSONMax {
		stub, _ := json.Marshal(map[string]any{"truncated": true, "size": len(out)})
		return string(stub)
	}
	return string(out)
}
