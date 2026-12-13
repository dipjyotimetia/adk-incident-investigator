// Package estate describes the synthetic checkout and payments microservice
// estate the investigator demo investigates. Ownership and dependency metadata
// ship with the services so runbooks and evidence look production-like.
package estate

// Service is one named process in the demo estate.
type Service struct {
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	Owner       string   `json:"owner"`
	Slack       string   `json:"slack"`
	Version     string   `json:"version"`
	Language    string   `json:"language"`
	DependsOn   []string `json:"depends_on"`
	Runbook     string   `json:"runbook"`
	SLO         string   `json:"slo"`
	Ports       []string `json:"ports,omitempty"`
	Description string   `json:"description"`
}

// Services is the fixed catalogue. Versions are the "healthy baseline";
// scenario seeds may record a different deploy SHA on top.
var Services = []Service{
	{
		Name: "api-gateway", Role: "edge", Owner: "platform-edge", Slack: "#platform-edge",
		Version: "1.12.3", Language: "Go", DependsOn: []string{"checkout", "inventory"},
		Runbook: "runbooks/checkout-latency.md", SLO: "p99 < 400ms, error ratio < 0.5%",
		Description: "Terminates TLS, authenticates sessions, routes to checkout and inventory.",
	},
	{
		Name: "checkout", Role: "orchestration", Owner: "checkout-team", Slack: "#checkout",
		Version: "2.8.1", Language: "Go", DependsOn: []string{"payment-auth", "inventory", "notifications", "order-saga"},
		Runbook: "runbooks/checkout-latency.md", SLO: "order success ratio > 99.5%",
		Description: "Builds the cart total, reserves stock, starts the order saga, and returns a payment intent.",
	},
	{
		Name: "payment-auth", Role: "payments", Owner: "payments-core", Slack: "#payments-core",
		Version: "3.4.0", Language: "Go", DependsOn: []string{"postgres", "card-network"},
		Runbook: "runbooks/capture-timeout.md", SLO: "auth p95 < 250ms, decline success > 99%",
		Description: "Idempotent authorise and capture against the card network; writes the transactional outbox.",
	},
	{
		Name: "outbox-relay", Role: "payments", Owner: "payments-core", Slack: "#payments-core",
		Version: "1.9.2", Language: "Go", DependsOn: []string{"postgres", "kafka"},
		Runbook: "runbooks/outbox-relay-stall.md", SLO: "outbox age p99 < 5s",
		Description: "Publishes outbox rows to Kafka with trace context in headers.",
	},
	{
		Name: "settlement", Role: "payments", Owner: "payments-ledger", Slack: "#payments-ledger",
		Version: "1.4.1", Language: "Go", DependsOn: []string{"kafka", "postgres"},
		Runbook: "runbooks/poison-message.md", SLO: "consumer lag < 100, DLQ depth = 0",
		Description: "Idempotent settlement consumer, ledger writer, and DLQ after three failed attempts.",
	},
	{
		Name: "order-saga", Role: "orchestration", Owner: "checkout-team", Slack: "#checkout",
		Version: "1.6.0", Language: "Go", DependsOn: []string{"payment-auth", "inventory", "notifications"},
		Runbook: "runbooks/capture-timeout.md", SLO: "stuck saga count = 0",
		Description: "Coordinates reserve, authorise, capture, and compensations when a step fails.",
	},
	{
		Name: "inventory", Role: "catalog", Owner: "catalog-team", Slack: "#catalog",
		Version: "4.2.0", Language: "Go", DependsOn: []string{"postgres", "redis"},
		Runbook: "runbooks/cache-stampede.md", SLO: "reserve success > 99.9%, cache hit ratio > 90%",
		Description: "Stock reservation and release with a Redis cache in front of Postgres.",
	},
	{
		Name: "notifications", Role: "comms", Owner: "growth-eng", Slack: "#growth-eng",
		Version: "2.1.4", Language: "Go", DependsOn: []string{"kafka", "email-provider"},
		Runbook: "runbooks/checkout-latency.md", SLO: "send success > 99%",
		Description: "Order confirmation and failure emails; consumes checkout events.",
	},
}

// ByName returns a service or false.
func ByName(name string) (Service, bool) {
	for _, s := range Services {
		if s.Name == name {
			return s, true
		}
	}
	return Service{}, false
}

// Names returns every service name.
func Names() []string {
	out := make([]string, len(Services))
	for i, s := range Services {
		out[i] = s.Name
	}
	return out
}
