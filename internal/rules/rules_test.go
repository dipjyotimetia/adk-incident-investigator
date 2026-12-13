package rules

import "testing"

func TestRejectsCode(t *testing.T) {
	_, err := Parse(map[string]any{"name": "x", "when": []any{map[string]any{"field": "script", "op": "eq", "value": "os.Exit(1)"}}})
	if err == nil {
		t.Fatal("expected rejection")
	}
}
