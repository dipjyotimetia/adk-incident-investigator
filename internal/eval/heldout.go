package eval

import "github.com/dipjyoti-metia/incident-investigator/internal/domain"

// HeldOut faults are scored apart from the public catalogue. Their names are
// not used in prompts or the README. Evidence states the mechanism; it does
// not use an OpenTelemetry Demo flag name.
var HeldOut = []domain.Fault{
	{
		Name: "hx_relay_gap", Component: "outbox-relay",
		Mechanism: "outbox rows sitting unpublished",
		Action:    "restart-service", Args: map[string]any{"service": "outbox-relay"},
		Summary: "The publisher stopped while the consumer was idle.",
		Symptom: "unpublished rows",
	},
	{
		Name: "hx_auth_capture_gap", Component: "payment-auth",
		Mechanism: "capture amount diverged from authorisation",
		Action:    "run-saga-compensation", Args: map[string]any{"reason": "capture diverged"},
		Summary: "Capture and authorisation no longer match.",
		Symptom: "amount mismatch",
	},
}
