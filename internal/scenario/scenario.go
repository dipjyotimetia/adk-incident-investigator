// Package scenario defines demo incident scenarios with seeded multi-service
// telemetry, red herrings, and a ground-truth root cause the agent must dig for.
package scenario

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/domain"
	"github.com/dipjyoti-metia/incident-investigator/internal/estate"
)

// Alert is the Alertmanager-shaped tip that wakes the investigator.
type Alert struct {
	Name     string `json:"alertname"`
	Service  string `json:"service"`
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
}

// Scenario is one runnable demo incident.
type Scenario struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Fault        string   `json:"fault"` // domain.Fault name the eval/remediation catalogue uses
	Alert        Alert    `json:"alert"`
	RootCause    string   `json:"root_cause"`
	Remediation  string   `json:"remediation"`
	RedHerrings  []string `json:"red_herrings"`
	EvidenceHint string   `json:"evidence_hint"` // what a careful investigator should notice
	Seed         int64    `json:"seed"`
}

// Catalogue is every public demo scenario. IDs are stable for make targets.
var Catalogue = []Scenario{
	{
		ID:    "pool-exhaustion",
		Title: "Settlement pool exhaustion after a bad deploy",
		Description: "Checkout 5xx climb after settlement v1.4.2. A slow ledger SELECT holds " +
			"connections until the pool saturates and errors cascade through payment-auth and the gateway.",
		Fault: "ledgerDbLockContention",
		Alert: Alert{
			Name: "CheckoutErrorBudgetBurn", Service: "checkout", Severity: "page",
			Summary: "Checkout error ratio burned the 1h budget; gateway 502s rising",
		},
		RootCause: "settlement deploy 1.4.2 (commit a3f91c2) introduced an unindexed ledger lookup that " +
			"holds DB connections under load; connection pool exhaustion cascades upstream",
		Remediation: "restart-service settlement (returns the process to the previous binary in this demo) " +
			"and disable the lock-contention fault flag",
		RedHerrings: []string{
			"inventory deployed 12m earlier with a harmless config tweak",
			"notifications p95 climbed because checkout stopped emitting confirm events",
			"paymentV2 flag was enabled yesterday and looks suspicious in the flag list",
			"a brief Kafka lag bump recovered before the page; not causal",
		},
		EvidenceHint: "Correlated error spans share one trace across api-gateway → checkout → payment-auth → settlement. " +
			"Settlement logs show 'connection pool exhausted' and 'lock timeout' starting at the deploy timestamp.",
		Seed: 2026121301,
	},
	{
		ID:    "provider-retry-storm",
		Title: "Card network degradation amplified by retries",
		Description: "Capture timeouts and stuck sagas. The third-party card network slowed; " +
			"payment-auth retries without jitter amplified load and left orders authorised-but-not-captured.",
		Fault: "captureTimeout",
		Alert: Alert{
			Name: "SagaStuck", Service: "order-saga", Severity: "page",
			Summary: "Order sagas stuck after authorisation; capture timeouts rising",
		},
		RootCause: "card-network p99 latency rose above the capture deadline; payment-auth retry storm " +
			"(max 8, no jitter) amplified outbound concurrency and left sagas stuck",
		Remediation: "run-saga-compensation to void/release stuck authorisations, then clear the captureTimeout flag",
		RedHerrings: []string{
			"settlement was restarted overnight for a routine patch and looks recently dirty",
			"one schema-validation warning remains in the log lookback from a prior incident",
			"inventory stock-sync lag is elevated but reservations still succeed",
			"DLQ depth is zero, which can trick a hurried on-call into blaming Kafka anyway",
		},
		EvidenceHint: "payment-auth logs cite card-network timeout and retry_count. Traces show capture spans " +
			"timing out while authorise spans succeed. Metrics: payment_capture_timeouts_total rising, DLQ flat.",
		Seed: 2026121302,
	},
	{
		ID:    "cache-stampede",
		Title: "Inventory cache stampede after a TTL change",
		Description: "Checkout latency burns after an inventory feature-flag shortened the Redis TTL. " +
			"Cold-cache stampedes hammer Postgres and starve reserve calls.",
		Fault: "cacheStampede",
		Alert: Alert{
			Name: "CheckoutLatencyBurn", Service: "checkout", Severity: "page",
			Summary: "Checkout p99 above 2s; inventory reserve latency dominating",
		},
		RootCause: "flag inventoryCacheTTLAggressive shortened Redis TTL from 10m to 5s; " +
			"under peak traffic the cache miss storm saturated the inventory Postgres pool",
		Remediation: "toggle-flag inventoryCacheTTLAggressive=false (and the cacheStampede fault) to restore the 10m TTL",
		RedHerrings: []string{
			"api-gateway rolled out a TLS cipher change at the same minute (no latency impact alone)",
			"settlement consumer lag ticks up because checkout retries re-publish events",
			"a payment-auth deploy from two hours ago is still in the recent-deploys list",
			"notifications error rate ticks up from missing order-confirmed events",
		},
		EvidenceHint: "inventory logs show cache_miss_storm and postgres queue wait. Flag list shows " +
			"inventoryCacheTTLAggressive=on flipped minutes before the burn. Traces bottleneck on inventory.reserve.",
		Seed: 2026121303,
	},
	{
		ID:    "flag-schema-skew",
		Title: "Feature flag enables a schema the consumer rejects",
		Description: "DLQ depth climbs after paymentEventV2 is enabled. The producer emits schema v2; " +
			"settlement still expects v1 and rejects the payload.",
		Fault: "schemaVersionSkew",
		Alert: Alert{
			Name: "SettlementDLQDepth", Service: "settlement", Severity: "page",
			Summary: "Payments DLQ depth is above zero; unsupported schema version",
		},
		RootCause: "flag paymentEventV2 enabled on payment-auth without a matching settlement consumer rollout; " +
			"schema v2 events are rejected and land in the DLQ",
		Remediation: "pause-consumer settlement until the contract is fixed (or disable paymentEventV2 / schemaVersionSkew)",
		RedHerrings: []string{
			"settlement binary was also deployed today, inviting blame for the consumer itself",
			"auth decline ratio is slightly high from normal evening traffic noise",
			"outbox age is fine, so the relay looks healthy and can distract from the consumer contract",
			"a single poisonMessage-shaped log line from last week sits in the lookback window",
		},
		EvidenceHint: "Flags show paymentEventV2=on. Settlement logs say unsupported schema version=2. " +
			"DLQ payloads carry schema_version=2 while the consumer build advertises schema_version=1.",
		Seed: 2026121304,
	},
}

// ByID returns a scenario or false.
func ByID(id string) (Scenario, bool) {
	for _, s := range Catalogue {
		if s.ID == id {
			return s, true
		}
	}
	return Scenario{}, false
}

// FaultFor returns the domain fault wired to the scenario.
func FaultFor(s Scenario) (domain.Fault, error) {
	f, ok := domain.FaultByName(s.Fault)
	if !ok {
		return domain.Fault{}, fmt.Errorf("scenario %s references unknown fault %q", s.ID, s.Fault)
	}
	return f, nil
}

// RNG returns a deterministic source for the scenario seed.
func RNG(s Scenario) *rand.Rand {
	return rand.New(rand.NewSource(s.Seed))
}

// NowAnchor is the fixed demo clock origin used when a store clock is unset.
func NowAnchor() time.Time {
	return time.Date(2026, 12, 13, 6, 0, 0, 0, time.UTC)
}

// VersionOf returns the estate baseline version for a service.
func VersionOf(name string) string {
	if svc, ok := estate.ByName(name); ok {
		return svc.Version
	}
	return "0.0.0"
}
