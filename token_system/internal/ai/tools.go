package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"token_system/internal/store"
)

type ToolResult struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

type Registry struct {
	Store  *store.Store
	Search func(ctx context.Context, tenantID int64, query string, kbID int64) ([]Hit, error)
}

func (r *Registry) Execute(ctx context.Context, tenantID int64, name string, args map[string]any) (ToolResult, error) {
	name = strings.TrimSpace(name)
	tool, ok, err := r.Store.ToolEnabledForTenant(tenantID, name)
	if err != nil {
		return ToolResult{}, err
	}
	if !ok {
		return ToolResult{}, fmt.Errorf("tool %s is not enabled", name)
	}
	if err := ValidateJSONSchema(tool.SchemaJSON, args); err != nil {
		return ToolResult{}, err
	}
	switch name {
	case "time_now":
		return ToolResult{Name: name, Content: time.Now().UTC().Format(time.RFC3339)}, nil
	case "echo":
		text, _ := args["text"].(string)
		return ToolResult{Name: name, Content: text}, nil
	case "kb_search":
		query, _ := args["query"].(string)
		var kbID int64
		switch v := args["kb_id"].(type) {
		case float64:
			kbID = int64(v)
		case int64:
			kbID = v
		case json.Number:
			n, _ := v.Int64()
			kbID = n
		}
		if r.Search == nil {
			return ToolResult{Name: name, Content: "search unavailable"}, nil
		}
		hits, err := r.Search(ctx, tenantID, query, kbID)
		if err != nil {
			return ToolResult{}, err
		}
		raw, _ := json.Marshal(hits)
		return ToolResult{Name: name, Content: string(raw)}, nil
	default:
		return ToolResult{}, fmt.Errorf("tool %s has no runtime handler", name)
	}
}

func OpenAITools(tools []store.Tool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		var params any
		_ = json.Unmarshal(t.SchemaJSON, &params)
		desc := t.Name
		if m, ok := params.(map[string]any); ok {
			if d, _ := m["description"].(string); d != "" {
				desc = d
			}
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        t.Name,
				"description": desc,
				"parameters":  params,
			},
		})
	}
	return out
}
