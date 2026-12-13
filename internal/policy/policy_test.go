package policy

import "testing"

func TestDecide(t *testing.T) {
	tests := []struct {
		name   string
		action string
		args   map[string]any
		route  string
		tier   int
	}{
		{
			name:   "catalogue tier wins over model claim",
			action: "replay-dlq",
			args:   map[string]any{"topic": "payments.dlq", "disable_flag": "poisonMessage"},
			route:  "needs_approval",
			tier:   3,
		},
		{
			name:   "unknown action",
			action: "drop-database",
			route:  "no_action",
		},
		{
			name:   "none is tier zero",
			action: "none",
			route:  "no_action",
		},
		{
			name:   "toggle unknown flag",
			action: "toggle-flag",
			args:   map[string]any{"name": "deleteProd", "enabled": true},
			route:  "no_action",
		},
		{
			name:   "shadow mode allowed",
			action: "activate-rule-shadow",
			args:   map[string]any{"name": "visa_new_device", "mode": "shadow", "when": []any{map[string]any{"field": "card_brand"}}},
			route:  "needs_approval",
		},
		{
			name:   "active mode rejected",
			action: "activate-rule-shadow",
			args:   map[string]any{"name": "visa_new_device", "mode": "active", "when": []any{map[string]any{"field": "card_brand"}}},
			route:  "no_action",
		},
		{
			name:   "scale above bound",
			action: "scale-consumer",
			args:   map[string]any{"service": "settlement", "replicas": 9},
			route:  "no_action",
		},
		{
			name:   "scale within bound",
			action: "scale-consumer",
			args:   map[string]any{"service": "settlement", "replicas": float64(3)},
			route:  "needs_approval",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Decide(tt.action, tt.args)
			if d.Route != tt.route {
				t.Fatalf("route=%q want %q (%+v)", d.Route, tt.route, d)
			}
			if tt.tier != 0 && d.Tier != tt.tier {
				t.Fatalf("tier=%d want %d (%+v)", d.Tier, tt.tier, d)
			}
		})
	}
}
