package validate

import "strings"

// JSON Schema documents are configuration for Validate, not Forward.
// They describe the protocol subset this phase accepts.
var (
	ChatCompletionsSchema = []byte(`{
  "$id": "gateway://v1/chat/completions",
  "type": "object",
  "required": ["model", "messages"],
  "properties": {
    "model": {"type": "string"},
    "messages": {"type": "array"},
    "temperature": {"type": "number"},
    "top_p": {"type": "number"},
    "max_tokens": {"type": "integer"},
    "max_completion_tokens": {"type": "integer"},
    "stream": {"type": "boolean"},
    "tools": {"type": "array"}
  }
}`)
	CompletionsSchema = []byte(`{
  "$id": "gateway://v1/completions",
  "type": "object",
  "required": ["model", "prompt"],
  "properties": {
    "model": {"type": "string"},
    "prompt": {"type": ["string", "array"]},
    "temperature": {"type": "number"},
    "top_p": {"type": "number"},
    "max_tokens": {"type": "integer"},
    "stream": {"type": "boolean"}
  },
  "not": {"required": ["messages"]}
}`)
	EmbeddingsSchema = []byte(`{
  "$id": "gateway://v1/embeddings",
  "type": "object",
  "required": ["model", "input"],
  "properties": {
    "model": {"type": "string"},
    "input": {"type": ["string", "array"]}
  },
  "not": {"anyOf": [
    {"required": ["stream"]},
    {"required": ["tools"]},
    {"required": ["messages"]},
    {"required": ["prompt"]}
  ]}
}`)
)

type protoSchema struct {
	Name        string
	Required    []string
	Forbidden   []string
	AllowStream bool
}

func ProtocolSchema(path string) []byte {
	switch normalizePath(path) {
	case "/v1/chat/completions":
		return ChatCompletionsSchema
	case "/v1/completions":
		return CompletionsSchema
	case "/v1/embeddings":
		return EmbeddingsSchema
	default:
		return nil
	}
}

func schemaFor(path string) (protoSchema, bool) {
	switch normalizePath(path) {
	case "/v1/chat/completions":
		return protoSchema{Name: "chat", Required: []string{"messages"}, AllowStream: true}, true
	case "/v1/completions":
		return protoSchema{Name: "completions", Required: []string{"prompt"}, Forbidden: []string{"messages", "input"}, AllowStream: true}, true
	case "/v1/embeddings":
		return protoSchema{Name: "embeddings", Required: []string{"input"}, Forbidden: []string{"messages", "prompt", "stream", "tools", "tool_choice", "max_tokens", "temperature"}, AllowStream: false}, true
	case "/v1/images/generations":
		return protoSchema{Name: "images", Required: []string{"prompt"}, Forbidden: []string{"messages", "stream"}, AllowStream: false}, true
	case "/v1/videos":
		return protoSchema{Name: "videos", Required: []string{"prompt"}, Forbidden: []string{"messages", "stream"}, AllowStream: false}, true
	case "/v1/audio/speech":
		return protoSchema{Name: "speech", Required: []string{"input"}, Forbidden: []string{"messages", "stream"}, AllowStream: false}, true
	default:
		return protoSchema{}, false
	}
}

func normalizePath(path string) string {
	p := strings.TrimSpace(path)
	if i := strings.Index(p, "?"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return p
}
