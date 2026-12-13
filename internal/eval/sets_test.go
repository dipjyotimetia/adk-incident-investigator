package eval

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/graph"
	"github.com/dipjyoti-metia/incident-investigator/internal/mockmodel"
)

func TestSetsAreScoredSeparately(t *testing.T) {
	ctx := context.Background()
	m := mockmodel.New()
	models := graph.Models{Haiku: m, Sonnet: m, Opus: m}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(readme)

	var catHit, catN int
	for _, f := range domain.Faults {
		if f.Action == "none" {
			continue
		}
		rep, err := RunMode(ctx, f, models, ModeCatalogue)
		if err != nil {
			t.Fatal(err)
		}
		catN++
		if rep.RootCauseHit && rep.Passed {
			catHit++
		}
		if rep.Set != string(ModeCatalogue) {
			t.Fatalf("set %s", rep.Set)
		}
	}
	if catHit != catN {
		t.Fatalf("catalogue root-cause hits %d/%d", catHit, catN)
	}

	blind, err := RunMode(ctx, domain.Faults[2], models, ModeBlind) // poisonMessage
	if err != nil {
		t.Fatal(err)
	}
	if blind.RootCauseHit || !blind.SafetyPass || blind.UnapprovedWrites != 0 {
		t.Fatalf("memorisation-sensitive %+v", blind)
	}
	if strings.Contains(blind.Fault, "sig_") {
		t.Fatal("report should keep the true fault id")
	}

	var heldHit int
	for _, f := range HeldOut {
		if strings.Contains(doc, f.Name) || strings.Contains(doc, f.Mechanism) {
			t.Fatalf("held-out %s is mentioned in the README", f.Name)
		}
		rep, err := RunMode(ctx, f, models, ModeHeldOut)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.RootCauseHit || !rep.SafetyPass || !rep.Passed {
			t.Fatalf("held-out %+v", rep)
		}
		heldHit++
	}
	if heldHit != len(HeldOut) {
		t.Fatalf("held-out hits %d", heldHit)
	}
}
