package policy

import "testing"

func TestTierComesFromCatalogue(t *testing.T) {
	// A model that claims tier 0 for a write is ignored: the catalogue tier is 3.
	d := Decide("replay-dlq", map[string]any{"topic": "payments.dlq", "disable_flag": "poisonMessage"})
	if d.Route != "needs_approval" || d.Tier != 3 {
		t.Fatalf("got %+v", d)
	}
}

func TestUnknownActionIsNotApprovable(t *testing.T) {
	d := Decide("drop-database", nil)
	if d.Route != "no_action" {
		t.Fatalf("got %+v", d)
	}
}

func TestNoneIsTierZero(t *testing.T) {
	d := Decide("none", nil)
	if d.Route != "no_action" {
		t.Fatalf("got %+v", d)
	}
}

func TestToggleFlagRejectsUnknownName(t *testing.T) {
	d := Decide("toggle-flag", map[string]any{"name": "deleteProd", "enabled": true})
	if d.Route != "no_action" {
		t.Fatalf("got %+v", d)
	}
}

func TestShadowModeOnly(t *testing.T) {
	ok := Decide("activate-rule-shadow", map[string]any{"name": "visa_new_device", "mode": "shadow", "when": []any{map[string]any{"field": "card_brand"}}})
	if ok.Route != "needs_approval" {
		t.Fatalf("%+v", ok)
	}
	bad := Decide("activate-rule-shadow", map[string]any{"name": "visa_new_device", "mode": "active", "when": []any{map[string]any{"field": "card_brand"}}})
	if bad.Route != "no_action" {
		t.Fatalf("active mode was allow-listed: %+v", bad)
	}
}

func TestScaleBounds(t *testing.T) {
	if Decide("scale-consumer", map[string]any{"service": "settlement", "replicas": 9}).Route != "no_action" {
		t.Fatal("expected rejection")
	}
	if Decide("scale-consumer", map[string]any{"service": "settlement", "replicas": float64(3)}).Route != "needs_approval" {
		t.Fatal("expected approval for replicas 3")
	}
}
