package ai

import (
	"encoding/json"
	"fmt"
	"strings"
)

func ValidateJSONSchema(schema json.RawMessage, args map[string]any) error {
	if len(schema) == 0 {
		return fmt.Errorf("tool schema is empty")
	}
	var spec map[string]any
	if err := json.Unmarshal(schema, &spec); err != nil {
		return fmt.Errorf("tool schema is not JSON")
	}
	if args == nil {
		args = map[string]any{}
	}
	return checkObject(spec, args)
}

func checkObject(schema map[string]any, value map[string]any) error {
	if t, _ := schema["type"].(string); t != "" && t != "object" {
		return fmt.Errorf("schema type must be object")
	}
	props, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, raw := range required {
		name, _ := raw.(string)
		if name == "" {
			continue
		}
		if _, ok := value[name]; !ok {
			return fmt.Errorf("missing required field %s", name)
		}
	}
	additional, _ := schema["additionalProperties"].(bool)
	if !additional {
		for k := range value {
			if props != nil {
				if _, ok := props[k]; ok {
					continue
				}
			}
			if props == nil {
				continue
			}
			return fmt.Errorf("unexpected field %s", k)
		}
	}
	for name, raw := range props {
		got, ok := value[name]
		if !ok {
			continue
		}
		ps, _ := raw.(map[string]any)
		if err := checkValue(ps, got, name); err != nil {
			return err
		}
	}
	return nil
}

func checkValue(schema map[string]any, value any, name string) error {
	want, _ := schema["type"].(string)
	if want == "" {
		return nil
	}
	switch want {
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s must be string", name)
		}
	case "integer", "number":
		switch value.(type) {
		case float64, float32, int, int32, int64, json.Number:
		default:
			return fmt.Errorf("%s must be number", name)
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s must be boolean", name)
		}
	case "object":
		m, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("%s must be object", name)
		}
		return checkObject(schema, m)
	case "array":
		if _, ok := value.([]any); !ok {
			return fmt.Errorf("%s must be array", name)
		}
	}
	return nil
}

func ParseArgs(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "" {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("tool arguments must be a JSON object")
	}
	return out, nil
}
