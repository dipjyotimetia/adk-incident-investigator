package estate

import "testing"

func TestServicesHaveOwners(t *testing.T) {
	if len(Services) < 6 {
		t.Fatalf("expected a multi-service estate, got %d", len(Services))
	}
	seen := map[string]bool{}
	for _, s := range Services {
		if s.Name == "" || s.Owner == "" || s.Slack == "" || s.Version == "" || s.Runbook == "" {
			t.Fatalf("incomplete service %+v", s)
		}
		if seen[s.Name] {
			t.Fatalf("duplicate %s", s.Name)
		}
		seen[s.Name] = true
	}
	for _, want := range []string{"api-gateway", "checkout", "payment-auth", "inventory", "notifications", "settlement"} {
		if !seen[want] {
			t.Fatalf("missing %s", want)
		}
	}
}

func TestByName(t *testing.T) {
	s, ok := ByName("checkout")
	if !ok || s.Owner != "checkout-team" {
		t.Fatalf("%+v", s)
	}
	if _, ok := ByName("nope"); ok {
		t.Fatal("expected miss")
	}
}
