// Package redact keeps infrastructure names (clusters, nodes) away from
// tenants.
//
// Tenants buy GPU, storage and network; which cluster or node the platform
// puts them on is the platform's business. The platform side still needs the
// names to operate, so nothing is removed where it is produced or stored:
// error texts carry the names after DetailMark, and the HTTP layer cuts them
// off for tenant sessions (PublicText). Structured data is scrubbed key by key
// (ScrubJSON).
package redact

import (
	"bytes"
	"encoding/json"
	"strings"
)

// DetailMark separates the part of a message every audience may read from the
// part that names clusters, nodes or pools. Everything from the mark on is
// platform-only.
const DetailMark = "【集群明细】"

// PublicText is msg without its platform-only detail.
func PublicText(msg string) string {
	if i := strings.Index(msg, DetailMark); i >= 0 {
		return strings.TrimSpace(msg[:i])
	}
	// A text cut by a column length can end inside the mark.
	mark := []rune(DetailMark)
	runes := []rune(msg)
	for n := len(mark) - 1; n > 0; n-- {
		if len(runes) >= n && string(runes[len(runes)-n:]) == string(mark[:n]) {
			return strings.TrimSpace(string(runes[:len(runes)-n]))
		}
	}
	return msg
}

// Truncate cuts msg to at most max runes. The public part comes first, so a cut
// loses platform detail before it loses anything a tenant reads.
func Truncate(msg string, max int) string {
	runes := []rune(msg)
	if max <= 0 || len(runes) <= max {
		return msg
	}
	return string(runes[:max])
}

// InfraKeys are the JSON keys that identify infrastructure.
var InfraKeys = []string{"cluster_ref", "node_name"}

// ScrubJSON removes the named keys at any depth of a JSON document. A document
// that is empty or not valid JSON is returned unchanged: it cannot be scrubbed,
// and callers only hand it values the platform wrote itself.
func ScrubJSON(raw json.RawMessage, keys ...string) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw
	}
	if len(keys) == 0 {
		keys = InfraKeys
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep large integers and decimals exactly as written
	if err := dec.Decode(&doc); err != nil {
		return raw
	}
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[k] = struct{}{}
	}
	out, err := json.Marshal(scrub(doc, drop))
	if err != nil {
		return raw
	}
	return out
}

func scrub(v any, drop map[string]struct{}) any {
	switch t := v.(type) {
	case map[string]any:
		for k := range t {
			if _, ok := drop[k]; ok {
				delete(t, k)
				continue
			}
			t[k] = scrub(t[k], drop)
		}
		return t
	case []any:
		for i := range t {
			t[i] = scrub(t[i], drop)
		}
		return t
	default:
		return v
	}
}
