package token

import (
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	secret := []byte("test-secret")
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	args := map[string]any{"name": "poisonMessage", "enabled": false}
	tok := Sign(secret, "inc-1", "toggle-flag", args, now)

	tests := []struct {
		name    string
		token   string
		action  string
		args    map[string]any
		at      time.Time
		wantErr bool
	}{
		{
			name:   "round trip",
			token:  tok,
			action: "toggle-flag",
			args:   args,
			at:     now.Add(time.Minute),
		},
		{
			name:    "args mismatch",
			token:   tok,
			action:  "toggle-flag",
			args:    map[string]any{"name": "poisonMessage", "enabled": true},
			at:      now,
			wantErr: true,
		},
		{
			name:    "expired",
			token:   tok,
			action:  "toggle-flag",
			args:    args,
			at:      now.Add(TTL + time.Second),
			wantErr: true,
		},
		{
			name:    "malformed",
			token:   "not-a-token",
			action:  "toggle-flag",
			args:    args,
			at:      now,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Verify(secret, tt.token, "inc-1", tt.action, tt.args, tt.at)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestArgsHashKeyOrder(t *testing.T) {
	a := ArgsHash(map[string]any{"b": 1, "a": 2})
	b := ArgsHash(map[string]any{"a": 2, "b": 1})
	if a != b {
		t.Fatalf("hash depends on key order: %s vs %s", a, b)
	}
}
