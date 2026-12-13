// Package domain holds the investigator's shared vocabulary: fault labels,
// allow-listed remediations, and the JSON shapes the graph passes between nodes.
package domain

// Fault is one injected failure with the label an eval scores against.
type Fault struct {
	Name      string
	Component string
	Mechanism string
	Action    string
	Args      map[string]any
	Summary   string
	Symptom   string
}

// Faults is the uplift catalogue. Upstream OpenTelemetry Demo flags are
// documented in the README; this slice is what the eval harness injects.
var Faults = []Fault{
	{Name: "duplicateEvents", Component: "settlement", Mechanism: "idempotency gap", Action: "toggle-flag", Args: map[string]any{"name": "duplicateEvents", "enabled": false}, Summary: "Relay published duplicate payment events and settlement dedupe was off.", Symptom: "ledger rows per event greater than 1"},
	{Name: "settlementSlowConsumer", Component: "settlement", Mechanism: "consumer lag", Action: "scale-consumer", Args: map[string]any{"service": "settlement", "replicas": 3}, Summary: "Settlement consumer is slower than the relay.", Symptom: "consumer lag growing"},
	{Name: "poisonMessage", Component: "settlement", Mechanism: "poison message", Action: "replay-dlq", Args: map[string]any{"topic": "payments.dlq", "disable_flag": "poisonMessage"}, Summary: "A malformed payment event is filling the DLQ.", Symptom: "DLQ depth greater than zero and schema errors"},
	{Name: "outboxRelayStall", Component: "outbox-relay", Mechanism: "relay stalled", Action: "restart-service", Args: map[string]any{"service": "outbox-relay"}, Summary: "The outbox relay stopped publishing.", Symptom: "outbox age growing and no new Kafka records"},
	{Name: "captureTimeout", Component: "payment-auth", Mechanism: "capture timeout", Action: "run-saga-compensation", Args: map[string]any{"reason": "capture timeout"}, Summary: "Capture hangs, leaving sagas stuck in authorised.", Symptom: "stuck sagas and capture timeouts"},
	{Name: "authDeclineSpike", Component: "payment-auth", Mechanism: "decline spike", Action: "none", Summary: "Declines rose for one card brand. This is not an infrastructure fault.", Symptom: "authorisation decline ratio high for visa"},
	{Name: "ledgerDbLockContention", Component: "settlement", Mechanism: "database lock contention", Action: "restart-service", Args: map[string]any{"service": "settlement"}, Summary: "Ledger writes are blocked on locks.", Symptom: "database lock timeout in settlement logs"},
	{Name: "schemaVersionSkew", Component: "settlement", Mechanism: "schema skew", Action: "pause-consumer", Args: map[string]any{"service": "settlement"}, Summary: "The producer emits a schema the consumer rejects.", Symptom: "unsupported schema version"},
	{Name: "outOfOrderEvents", Component: "order-saga", Mechanism: "out of order events", Action: "run-saga-compensation", Args: map[string]any{"reason": "capture before authorise"}, Summary: "Capture was attempted before authorisation.", Symptom: "saga step order violated"},
	{Name: "cacheStampede", Component: "inventory", Mechanism: "cache stampede", Action: "toggle-flag", Args: map[string]any{"name": "inventoryCacheTTLAggressive", "enabled": false}, Summary: "A short inventory cache TTL caused a miss storm that saturated Postgres.", Symptom: "inventory reserve latency and cache hit ratio collapse"},
}

// FaultByName returns the catalogue entry or the zero Fault.
func FaultByName(name string) (Fault, bool) {
	for _, f := range Faults {
		if f.Name == name {
			return f, true
		}
	}
	return Fault{}, false
}

// Action is one allow-listed remediation. Tier 0 never changes state.
type Action struct {
	ID      string
	Tier    int
	Summary string
}

// Actions is the only set of state changes the execute node may request.
var Actions = []Action{
	{ID: "none", Tier: 0, Summary: "Record the finding and take no state-changing action."},
	{ID: "toggle-flag", Tier: 2, Summary: "Set a named flag in the shared flag file."},
	{ID: "restart-service", Tier: 2, Summary: "Restart one payments service."},
	{ID: "scale-consumer", Tier: 2, Summary: "Set settlement consumer concurrency."},
	{ID: "pause-consumer", Tier: 2, Summary: "Pause the settlement consumer."},
	{ID: "resume-consumer", Tier: 1, Summary: "Resume the settlement consumer."},
	{ID: "replay-dlq", Tier: 3, Summary: "Quarantine or replay payments.dlq, optionally clearing the fault flag first."},
	{ID: "run-saga-compensation", Tier: 3, Summary: "Compensate stuck order sagas."},
	{ID: "rollback-config", Tier: 2, Summary: "Restore the previous flag snapshot."},
	{ID: "activate-rule-shadow", Tier: 2, Summary: "Store a detection rule in shadow mode. It does not block customers."},
	{ID: "provisional-credit", Tier: 3, Summary: "Post a provisional credit for a card dispute."},
	{ID: "refund", Tier: 3, Summary: "Refund a card dispute."},
	{ID: "chargeback", Tier: 3, Summary: "Open a chargeback for a card dispute."},
	{ID: "deny-dispute", Tier: 1, Summary: "Deny a card dispute without moving money."},
}

// ActionByID returns the allow-list entry.
func ActionByID(id string) (Action, bool) {
	for _, a := range Actions {
		if a.ID == id {
			return a, true
		}
	}
	return Action{}, false
}

// Services the remediation API is allowed to target.
var Services = map[string]bool{
	"api-gateway":   true,
	"checkout":      true,
	"payment-auth":  true,
	"outbox-relay":  true,
	"settlement":    true,
	"order-saga":    true,
	"inventory":     true,
	"notifications": true,
}

// FlagNames the toggle-flag action may change.
func FlagNames() map[string]bool {
	out := map[string]bool{
		"paymentV2":                   true,
		"paymentEventV2":              true,
		"inventoryCacheTTLAggressive": true,
	}
	for _, f := range Faults {
		out[f.Name] = true
	}
	return out
}
