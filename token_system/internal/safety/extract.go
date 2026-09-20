package safety

import (
	"encoding/json"
	"strings"
)

func ExtractInputTexts(path string, body []byte) []string {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return nil
	}
	switch {
	case strings.Contains(path, "/chat/completions"):
		return extractChatMessages(obj["messages"], true)
	case strings.HasSuffix(path, "/completions"):
		return flattenText(obj["prompt"])
	case strings.Contains(path, "/embeddings"):
		return flattenText(obj["input"])
	default:
		out := extractChatMessages(obj["messages"], true)
		out = append(out, flattenText(obj["prompt"])...)
		out = append(out, flattenText(obj["input"])...)
		return out
	}
}

func ExtractOutputText(path, contentType string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") || looksLikeSSE(body) {
		return extractSSEText(body)
	}
	return extractJSONCompletion(body)
}

func extractChatMessages(raw any, inputOnly bool) []string {
	arr, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0)
	for _, item := range arr {
		msg, _ := item.(map[string]any)
		role, _ := msg["role"].(string)
		if inputOnly && role != "user" && role != "system" && role != "developer" {
			continue
		}
		out = append(out, flattenText(msg["content"])...)
	}
	return out
}

func flattenText(v any) []string {
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		return []string{t}
	case []any:
		out := make([]string, 0)
		for _, item := range t {
			switch p := item.(type) {
			case string:
				if strings.TrimSpace(p) != "" {
					out = append(out, p)
				}
			case map[string]any:
				if s, ok := p["text"].(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func extractJSONCompletion(body []byte) string {
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return ""
	}
	choices, _ := obj["choices"].([]any)
	parts := make([]string, 0)
	for _, c := range choices {
		ch, _ := c.(map[string]any)
		if msg, ok := ch["message"].(map[string]any); ok {
			parts = append(parts, flattenText(msg["content"])...)
		}
		if s, ok := ch["text"].(string); ok && strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
		if delta, ok := ch["delta"].(map[string]any); ok {
			parts = append(parts, flattenText(delta["content"])...)
		}
	}
	return strings.Join(parts, "")
}

func extractSSEText(body []byte) string {
	parts := make([]string, 0)
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		if t := extractJSONCompletion([]byte(payload)); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "")
}

func looksLikeSSE(body []byte) bool {
	s := strings.TrimSpace(string(body))
	return strings.HasPrefix(s, "data:") || strings.Contains(s, "\ndata:")
}

func RewriteJSONCompletion(body []byte, replacer func(string) string) []byte {
	if replacer == nil {
		return body
	}
	var obj map[string]any
	if err := json.Unmarshal(body, &obj); err != nil {
		return body
	}
	choices, ok := obj["choices"].([]any)
	if !ok {
		return body
	}
	changed := false
	for i, c := range choices {
		ch, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if msg, ok := ch["message"].(map[string]any); ok {
			if s, ok := msg["content"].(string); ok {
				ns := replacer(s)
				if ns != s {
					msg["content"] = ns
					changed = true
				}
			}
			ch["message"] = msg
		}
		if s, ok := ch["text"].(string); ok {
			ns := replacer(s)
			if ns != s {
				ch["text"] = ns
				changed = true
			}
		}
		choices[i] = ch
	}
	if !changed {
		return body
	}
	obj["choices"] = choices
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}

func RewriteSSEChunk(chunk []byte, replacer func(string) string) []byte {
	if replacer == nil || len(chunk) == 0 {
		return chunk
	}
	lines := strings.Split(string(chunk), "\n")
	changed := false
	for i, line := range lines {
		trim := strings.TrimRight(line, "\r")
		if !strings.HasPrefix(strings.TrimSpace(trim), "data:") {
			continue
		}
		prefix := ""
		rest := trim
		if strings.HasPrefix(trim, "data:") {
			prefix = "data: "
			rest = strings.TrimSpace(strings.TrimPrefix(trim, "data:"))
		}
		if rest == "" || rest == "[DONE]" {
			continue
		}
		rewritten := RewriteJSONCompletion([]byte(rest), replacer)
		if string(rewritten) != rest {
			lines[i] = strings.TrimRight(prefix, " ") + " " + string(rewritten)
			if strings.HasSuffix(line, "\r") {
				lines[i] += "\r"
			}
			changed = true
		}
	}
	if !changed {
		return chunk
	}
	return []byte(strings.Join(lines, "\n"))
}

func IsCompletionPath(path string) bool {
	return strings.Contains(path, "/chat/completions") || strings.HasSuffix(path, "/completions")
}
