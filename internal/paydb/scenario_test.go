package paydb

import (
	"strings"
	"testing"

	"github.com/dipjyoti-metia/incident-investigator/internal/scenario"
)

func TestApplyScenarioSeedsTelemetry(t *testing.T) {
	ctx := t.Context()
	s := newStore(t)
	sc, err := s.ApplyScenario(ctx, "pool-exhaustion")
	if err != nil {
		t.Fatal(err)
	}
	if sc.Fault != "ledgerDbLockContention" {
		t.Fatalf("fault %s", sc.Fault)
	}
	if !s.Flag(ctx, "ledgerDbLockContention") {
		t.Fatal("fault flag not enabled")
	}
	if s.ActiveScenario(ctx) != "pool-exhaustion" {
		t.Fatalf("active %q", s.ActiveScenario(ctx))
	}
	logs, err := s.Logs(ctx, 100)
	if err != nil || len(logs) == 0 {
		t.Fatalf("logs %d %v", len(logs), err)
	}
	var sawPool bool
	for _, l := range logs {
		if l.RequestID == "" || l.Version == "" {
			t.Fatalf("missing structured fields %+v", l)
		}
		if strings.Contains(l.Msg, "connection pool exhausted") {
			sawPool = true
		}
	}
	if !sawPool {
		t.Fatal("missing pool exhaustion signal")
	}
	deploys, err := s.Deploys(ctx, 10)
	if err != nil || len(deploys) < 2 {
		t.Fatalf("deploys %d %v", len(deploys), err)
	}
	metrics := s.MetricsText(ctx)
	if !strings.Contains(metrics, "db_pool_in_use") {
		t.Fatalf("metrics missing overlay: %s", metrics)
	}
}

func TestApplyScenarioUnknown(t *testing.T) {
	s := newStore(t)
	if _, err := s.ApplyScenario(t.Context(), "nope"); err == nil {
		t.Fatal("expected error")
	}
}

func TestAllScenariosApply(t *testing.T) {
	ctx := t.Context()
	for _, sc := range scenario.Catalogue {
		s := newStore(t)
		got, err := s.ApplyScenario(ctx, sc.ID)
		if err != nil {
			t.Fatalf("%s: %v", sc.ID, err)
		}
		if !s.Flag(ctx, got.Fault) {
			t.Fatalf("%s fault flag off", sc.ID)
		}
		logs, _ := s.Logs(ctx, 20)
		spans, _ := s.Spans(ctx, 20)
		if len(logs) == 0 || len(spans) == 0 {
			t.Fatalf("%s empty telemetry", sc.ID)
		}
	}
}
