package respcache

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"token_system/internal/snapshot"
)

const (
	MaxRequestBytes = 256 << 10
	MaxBodyBytes    = 1 << 20
	KeyVersion      = "resp-key-1"

	PathEmbeddings = "/v1/embeddings"
	PathChat       = "/v1/chat/completions"
	PathCompletion = "/v1/completions"
)

var errNotObject = errors.New("response cache: body is not a json object")

// MetricPath is the label value. Anything outside the three cacheable routes is "-".
func MetricPath(path string) string {
	switch path {
	case PathEmbeddings, PathChat, PathCompletion:
		return path
	default:
		return "-"
	}
}

func Applicable(path string) bool {
	return MetricPath(path) != "-"
}

// Fingerprint is the sorted, de-duplicated upstream model names.
// Blank names are ignored. The count is how many distinct names remain.
func Fingerprint(routes []snapshot.RouteTarget) (string, int) {
	seen := map[string]struct{}{}
	for _, rt := range routes {
		name := strings.TrimSpace(rt.UpstreamModel)
		if name == "" {
			continue
		}
		seen[name] = struct{}{}
	}
	if len(seen) == 0 {
		return "", 0
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ";"), len(names)
}

// BypassReason reports why a request must not touch Redis.
// An empty reason means the request may be looked up.
// "disabled" is decided by the caller, because it depends on the switch.
func BypassReason(path string, body []byte, internal, retry bool, degraded string, visible int, upstreams int) string {
	if !Applicable(path) {
		return "path"
	}
	if internal {
		return "internal"
	}
	if retry {
		return "retry"
	}
	if strings.TrimSpace(degraded) != "" {
		return "degraded"
	}
	if len(body) > MaxRequestBytes {
		return "body_too_large"
	}
	if visible <= 0 {
		return "no_route"
	}
	if upstreams > 1 {
		return "multi_upstream"
	}
	if !Eligible(path, body) {
		return "ineligible"
	}
	return ""
}

// Eligible is the per-route body rule. It does not check size, route count, or the switch.
func Eligible(path string, body []byte) bool {
	obj, ok := decodeObject(body)
	if !ok {
		return false
	}
	switch path {
	case PathEmbeddings:
		return valuePresent(obj["input"])
	case PathChat:
		return chatLike(obj) && !hasToolFields(obj)
	case PathCompletion:
		return chatLike(obj) && valuePresent(obj["prompt"])
	default:
		return false
	}
}

func chatLike(obj map[string]any) bool {
	temp, ok := obj["temperature"]
	if !ok || !isNumber(temp, "0") {
		return false
	}
	n, exists := obj["n"]
	if !exists || n == nil {
		return true
	}
	return isNumber(n, "1")
}

func hasToolFields(obj map[string]any) bool {
	for _, key := range []string{"tools", "functions", "tool_choice"} {
		if v, ok := obj[key]; ok && v != nil {
			return true
		}
	}
	return false
}

func valuePresent(v any) bool {
	if v == nil {
		return false
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	default:
		return true
	}
}

func isNumber(v any, canon string) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	return canonNumber(n) == canon
}

func decodeObject(body []byte) (map[string]any, bool) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, false
	}
	obj, ok := v.(map[string]any)
	return obj, ok
}
