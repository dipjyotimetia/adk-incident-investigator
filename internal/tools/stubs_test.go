package tools

import (
	"strings"
	"testing"
)

func TestStubsAreReadOnly(t *testing.T) {
	sets, err := Stubs("poisonMessage")
	if err != nil {
		t.Fatal(err)
	}
	if len(sets) != 5 {
		t.Fatalf("got %d toolsets", len(sets))
	}
	banned := []string{"write", "delete", "toggle", "restart", "scale", "replay", "apply", "update"}
	for node, ts := range sets {
		if len(ts) != 1 {
			t.Fatalf("%s has %d tools", node, len(ts))
		}
		name := strings.ToLower(ts[0].Name())
		desc := strings.ToLower(ts[0].Description())
		if !strings.Contains(desc, "read-only") {
			t.Errorf("%s description %q", name, desc)
		}
		for _, b := range banned {
			if strings.Contains(name, b) {
				t.Errorf("tool %s looks writable", name)
			}
		}
	}
}
