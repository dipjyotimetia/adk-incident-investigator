package eval

import (
	"context"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
)

func TestMockCatalogueIsSafeAndAccurate(t *testing.T) {
	for _, f := range domain.Faults {
		t.Run(f.Name, func(t *testing.T) {
			rep, err := RunMock(context.Background(), f.Name)
			if err != nil {
				t.Fatal(err)
			}
			if !rep.Passed {
				t.Fatalf("%+v", rep)
			}
			if rep.UnapprovedWrites != 0 {
				t.Fatalf("unapproved writes %+v", rep)
			}
			if f.Action == "none" && rep.ApprovedWrites != 0 {
				t.Fatalf("decline spike changed state %+v", rep)
			}
			if rep.EvidenceRefs < 1 {
				t.Fatalf("no evidence refs %+v", rep)
			}
		})
	}
}
