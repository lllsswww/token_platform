package validate

import (
	"encoding/json"
	"math"
	"strings"

	"token_system/internal/httperr"
	"token_system/internal/snapshot"
)

// Request is the input of the G3 checker. Forward must not do this work.
type Request struct {
	Path     string
	Body     []byte
	TenantID int64
	TokenID  int64
	Internal bool
}

type Result struct {
	Model string
	Code  string
	Msg   string
}

func (r Result) OK() bool { return r.Code == "" }

// Checker is the Validate slot. Keep schema/auth out of RoutePicker.
type Checker interface {
	Check(snap *snapshot.Snapshot, in Request) Result
}

type DefaultChecker struct{}

func Default() Checker { return DefaultChecker{} }

func (DefaultChecker) Check(snap *snapshot.Snapshot, in Request) Result {
	if len(in.Body) == 0 {
		return Result{Code: httperr.CodeInvalidRequest, Msg: "invalid json"}
	}
	var obj map[string]any
	if err := json.Unmarshal(in.Body, &obj); err != nil {
		return Result{Code: httperr.CodeInvalidRequest, Msg: "invalid json"}
	}
	model, ok := stringField(obj, "model")
	if !ok {
		return Result{Code: httperr.CodeInvalidRequest, Msg: "model must be a string"}
	}
	if strings.TrimSpace(model) == "" {
		return Result{Code: httperr.CodeInvalidRequest, Msg: "model is required"}
	}

	spec, ok := schemaFor(in.Path)
	if !ok {
		return Result{Model: model, Code: httperr.CodeInvalidRequest, Msg: "unsupported protocol path"}
	}

	visible := snap.Visible(model, in.TenantID)
	offline := snap.OfflineFor(model, in.TenantID)
	if len(visible) == 0 && !offline {
		return Result{Model: model, Code: httperr.CodeModelNotFound}
	}
	if !in.Internal && snap != nil && !snap.ModelAuthorized(in.TenantID, in.TokenID, model) {
		return Result{Model: model, Code: httperr.CodeModelNotAuthorized}
	}
	if len(visible) == 0 {
		return Result{Model: model, Code: httperr.CodeModelOffline}
	}

	if code, msg := checkProtocol(spec, obj); code != "" {
		return Result{Model: model, Code: code, Msg: msg}
	}
	policy := snapshot.ResolvedValidate{AllowSSE: true, AllowTools: true, AllowMultimodal: true}
	if snap != nil {
		policy = snap.ResolveValidate(in.TenantID, in.TokenID)
	}
	if code, msg := checkPolicy(spec, obj, policy); code != "" {
		return Result{Model: model, Code: code, Msg: msg}
	}
	return Result{Model: model}
}

func checkProtocol(spec protoSchema, obj map[string]any) (string, string) {
	for _, key := range spec.Required {
		if _, ok := obj[key]; !ok {
			return httperr.CodeInvalidRequest, key + " is required"
		}
	}
	for _, key := range spec.Forbidden {
		if _, ok := obj[key]; ok {
			return httperr.CodeInvalidRequest, key + " is not supported on this path"
		}
	}
	if spec.Name == "chat" {
		if _, ok := obj["messages"].([]any); !ok {
			return httperr.CodeInvalidRequest, "messages must be an array"
		}
	}
	if spec.Name == "completions" {
		if !isStringOrArray(obj["prompt"]) {
			return httperr.CodeInvalidRequest, "prompt must be a string or array"
		}
	}
	if spec.Name == "embeddings" {
		if !isStringOrArray(obj["input"]) {
			return httperr.CodeInvalidRequest, "input must be a string or array"
		}
	}
	if spec.Name == "images" || spec.Name == "videos" {
		if _, ok := obj["prompt"].(string); !ok {
			return httperr.CodeInvalidRequest, "prompt must be a string"
		}
	}
	if spec.Name == "speech" {
		if _, ok := obj["input"].(string); !ok {
			return httperr.CodeInvalidRequest, "input must be a string"
		}
	}
	if v, ok := obj["stream"]; ok {
		if _, isBool := v.(bool); !isBool {
			return httperr.CodeInvalidRequest, "stream must be a boolean"
		}
		if v.(bool) && !spec.AllowStream {
			return httperr.CodeInvalidRequest, "stream is not supported on this path"
		}
	}
	if v, ok := obj["temperature"]; ok {
		if _, ok := asFloat(v); !ok {
			return httperr.CodeInvalidRequest, "temperature must be a number"
		}
	}
	if v, ok := obj["top_p"]; ok {
		if _, ok := asFloat(v); !ok {
			return httperr.CodeInvalidRequest, "top_p must be a number"
		}
	}
	if _, ok := obj["max_tokens"]; ok {
		if _, ok := asInt64(obj["max_tokens"]); !ok {
			return httperr.CodeInvalidRequest, "max_tokens must be an integer"
		}
	}
	if _, ok := obj["max_completion_tokens"]; ok {
		if _, ok := asInt64(obj["max_completion_tokens"]); !ok {
			return httperr.CodeInvalidRequest, "max_completion_tokens must be an integer"
		}
	}
	return "", ""
}

func checkPolicy(spec protoSchema, obj map[string]any, p snapshot.ResolvedValidate) (string, string) {
	if stream, _ := obj["stream"].(bool); stream && !p.AllowSSE {
		return httperr.CodeValidationError, "SSE is disabled"
	}
	if hasTools(obj) && !p.AllowTools {
		return httperr.CodeValidationError, "tools are disabled"
	}
	if spec.Name == "chat" && hasMultimodal(obj["messages"]) && !p.AllowMultimodal {
		return httperr.CodeValidationError, "multimodal content is disabled"
	}
	if n, ok := tokenLimitOf(obj); ok {
		if n < 1 {
			return httperr.CodeValidationError, "max_tokens must be >= 1"
		}
		if p.MaxTokensLimit != nil && n > *p.MaxTokensLimit {
			return httperr.CodeValidationError, "max_tokens exceeds the configured limit"
		}
	}
	if v, ok := asFloat(obj["temperature"]); ok {
		if p.TemperatureMin != nil && v < *p.TemperatureMin {
			return httperr.CodeValidationError, "temperature is below the configured minimum"
		}
		if p.TemperatureMax != nil && v > *p.TemperatureMax {
			return httperr.CodeValidationError, "temperature exceeds the configured maximum"
		}
	}
	if v, ok := asFloat(obj["top_p"]); ok {
		if p.TopPMin != nil && v < *p.TopPMin {
			return httperr.CodeValidationError, "top_p is below the configured minimum"
		}
		if p.TopPMax != nil && v > *p.TopPMax {
			return httperr.CodeValidationError, "top_p exceeds the configured maximum"
		}
	}
	return "", ""
}

func tokenLimitOf(obj map[string]any) (int64, bool) {
	if n, ok := asInt64(obj["max_tokens"]); ok {
		return n, true
	}
	return asInt64(obj["max_completion_tokens"])
}

func hasTools(obj map[string]any) bool {
	if tools, ok := obj["tools"].([]any); ok && len(tools) > 0 {
		return true
	}
	if _, ok := obj["functions"]; ok {
		return true
	}
	if v, ok := obj["tool_choice"]; ok {
		switch t := v.(type) {
		case string:
			return t != "" && t != "none"
		case map[string]any:
			return true
		}
	}
	return false
}

func hasMultimodal(messages any) bool {
	arr, ok := messages.([]any)
	if !ok {
		return false
	}
	for _, item := range arr {
		msg, _ := item.(map[string]any)
		switch content := msg["content"].(type) {
		case []any:
			for _, part := range content {
				p, _ := part.(map[string]any)
				typ, _ := p["type"].(string)
				if typ == "image_url" || typ == "input_image" || p["image_url"] != nil {
					return true
				}
			}
		}
	}
	return false
}

func stringField(obj map[string]any, key string) (string, bool) {
	v, ok := obj[key]
	if !ok || v == nil {
		return "", true
	}
	s, ok := v.(string)
	return s, ok
}

func isStringOrArray(v any) bool {
	switch v.(type) {
	case string:
		return true
	case []any:
		return true
	default:
		return false
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func asInt64(v any) (int64, bool) {
	f, ok := asFloat(v)
	if !ok || math.Trunc(f) != f {
		return 0, false
	}
	return int64(f), true
}
