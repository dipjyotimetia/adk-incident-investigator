// Package jsonx pulls JSON objects out of model text and node outputs.
package jsonx

import (
	"encoding/json"
	"fmt"
	"strings"
)

// AsMap coerces a node output into a JSON object.
// Model text may be raw JSON or fenced in markdown.
func AsMap(in any) map[string]any {
	switch v := in.(type) {
	case map[string]any:
		return v
	case nil:
		return map[string]any{}
	case string:
		if m := ParseObject(v); m != nil {
			return m
		}
		return map[string]any{"": strings.TrimSpace(v)}
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return map[string]any{"": fmt.Sprint(v)}
		}
		if m := ParseObject(string(b)); m != nil {
			return m
		}
		return map[string]any{"": string(b)}
	}
}

// Field reads one key. A bool prints as "true" or "false".
func Field(in any, key string) string {
	m := AsMap(in)
	if key == "" {
		if v, ok := m[""]; ok {
			return fmt.Sprint(v)
		}
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// ParseObject returns the first JSON object in s, ignoring markdown fences.
func ParseObject(s string) map[string]any {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start < 0 || end <= start {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s[start:end+1]), &m); err != nil {
		return nil
	}
	return m
}

// Args reads an object field named args.
func Args(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	if a, ok := m["args"].(map[string]any); ok {
		return a
	}
	return map[string]any{}
}

// Truthy accepts the boolean true and the strings true and 1.
func Truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "true" || s == "1" || s == "yes"
	default:
		s := strings.ToLower(fmt.Sprint(v))
		return s == "true" || s == "1"
	}
}

// Clone shallow-copies a map.
func Clone(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
