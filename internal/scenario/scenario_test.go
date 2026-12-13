package scenario

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
)

func TestCatalogueFaultsExist(t *testing.T) {
	for _, s := range Catalogue {
		if _, err := FaultFor(s); err != nil {
			t.Fatal(err)
		}
		if s.ID == "" || s.Alert.Name == "" || s.RootCause == "" {
			t.Fatalf("incomplete scenario %+v", s)
		}
		if len(s.RedHerrings) < 2 {
			t.Fatalf("%s needs red herrings", s.ID)
		}
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	now := NowAnchor()
	for _, s := range Catalogue {
		a := Generate(s, now)
		b := Generate(s, now)
		if len(a.Logs) == 0 || len(a.Spans) == 0 || len(a.Deploys) == 0 {
			t.Fatalf("%s produced empty telemetry logs=%d spans=%d deploys=%d", s.ID, len(a.Logs), len(a.Spans), len(a.Deploys))
		}
		if len(a.Logs) != len(b.Logs) || len(a.Spans) != len(b.Spans) || len(a.Metrics) != len(b.Metrics) {
			t.Fatalf("%s non-deterministic lengths", s.ID)
		}
		if a.Logs[0].Msg != b.Logs[0].Msg || a.Spans[0].TraceID != b.Spans[0].TraceID {
			t.Fatalf("%s non-deterministic content", s.ID)
		}
	}
}

func TestGenerateStructuredLogsAndCrossServiceTraces(t *testing.T) {
	s, ok := ByID("pool-exhaustion")
	if !ok {
		t.Fatal("missing scenario")
	}
	b := Generate(s, NowAnchor())
	var sawTrace, sawJSON, sawPool bool
	services := map[string]bool{}
	for _, l := range b.Logs {
		if l.TraceID == "" || l.RequestID == "" || l.Version == "" {
			t.Fatalf("log missing ids: %+v", l)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l.Msg), &m); err != nil {
			t.Fatalf("msg not json: %s", l.Msg)
		}
		sawJSON = true
		if strings.Contains(l.Msg, "connection pool exhausted") {
			sawPool = true
		}
		services[l.Service] = true
	}
	for _, sp := range b.Spans {
		if strings.HasPrefix(sp.TraceID, "tr-pool-") {
			sawTrace = true
		}
	}
	if !sawJSON || !sawPool || !sawTrace {
		t.Fatalf("structured=%v pool=%v cross-trace=%v", sawJSON, sawPool, sawTrace)
	}
	for _, want := range []string{"api-gateway", "checkout", "payment-auth", "settlement"} {
		if !services[want] {
			t.Fatalf("missing service logs for %s", want)
		}
	}
	// Red herring deploy present.
	var sawInventoryDeploy bool
	for _, d := range b.Deploys {
		if d.Service == "inventory" {
			sawInventoryDeploy = true
		}
	}
	if !sawInventoryDeploy {
		t.Fatal("expected inventory red-herring deploy")
	}
}

func TestCacheStampedeEnablesTTLFlag(t *testing.T) {
	s, _ := ByID("cache-stampede")
	b := Generate(s, NowAnchor())
	if !b.Flags["inventoryCacheTTLAggressive"] {
		t.Fatal("expected TTL flag")
	}
	f, _ := domain.FaultByName(s.Fault)
	if f.Action != "toggle-flag" {
		t.Fatalf("action %s", f.Action)
	}
}

func TestProviderRetryStormLeavesDLQFlat(t *testing.T) {
	s, _ := ByID("provider-retry-storm")
	b := Generate(s, NowAnchor())
	for _, m := range b.Metrics {
		if m.Name == "settlement_dlq_depth" && m.Value != 0 {
			t.Fatalf("dlq should be flat, got %v", m.Value)
		}
		if m.Name == "card_network_p99_ms" && m.Value < 1000 {
			t.Fatalf("provider latency too low: %v", m.Value)
		}
	}
}

func TestFlagSchemaSkewCitesSchemaVersion(t *testing.T) {
	s, _ := ByID("flag-schema-skew")
	b := Generate(s, time.Date(2026, 12, 13, 7, 0, 0, 0, time.UTC))
	if !b.Flags["paymentEventV2"] {
		t.Fatal("paymentEventV2 should be on")
	}
	var sawReject bool
	for _, l := range b.Logs {
		if strings.Contains(l.Msg, "unsupported schema version=2") {
			sawReject = true
		}
	}
	if !sawReject {
		t.Fatal("missing schema reject log")
	}
}

func TestByIDUnknown(t *testing.T) {
	if _, ok := ByID("nope"); ok {
		t.Fatal("expected miss")
	}
}
