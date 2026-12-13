package token

import (
	"testing"
	"time"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	secret := []byte("test-secret")
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	args := map[string]any{"name": "poisonMessage", "enabled": false}
	tok := Sign(secret, "inc-1", "toggle-flag", args, now)
	if err := Verify(secret, tok, "inc-1", "toggle-flag", args, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Verify(secret, tok, "inc-1", "toggle-flag", map[string]any{"name": "poisonMessage", "enabled": true}, now); err == nil {
		t.Fatal("expected mismatch when args change")
	}
	if err := Verify(secret, tok, "inc-1", "toggle-flag", args, now.Add(TTL+time.Second)); err == nil {
		t.Fatal("expected expiry")
	}
}

func TestArgsHashKeyOrder(t *testing.T) {
	a := ArgsHash(map[string]any{"b": 1, "a": 2})
	b := ArgsHash(map[string]any{"a": 2, "b": 1})
	if a != b {
		t.Fatalf("hash depends on key order: %s vs %s", a, b)
	}
}
