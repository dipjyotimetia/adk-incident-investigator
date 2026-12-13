package scenario

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"github.com/dipjyoti-metia/incident-investigator/internal/estate"
	"github.com/google/uuid"
)

// LogLine is one structured application log the agent will search.
type LogLine struct {
	Service   string `json:"service"`
	Level     string `json:"level"`
	Msg       string `json:"msg"`
	TraceID   string `json:"trace_id"`
	RequestID string `json:"request_id"`
	Version   string `json:"version"`
	At        time.Time
}

// SpanLine is one span in a cross-service trace.
type SpanLine struct {
	TraceID  string `json:"trace_id"`
	Service  string `json:"service"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Detail   string `json:"detail"`
	Duration int64  `json:"duration_ms"`
	At       time.Time
}

// DeployEvent is a recent rollout the flags evidence node should see.
type DeployEvent struct {
	Service   string `json:"service"`
	Version   string `json:"version"`
	CommitSHA string `json:"commit_sha"`
	Actor     string `json:"actor"`
	Status    string `json:"status"`
	Changelog string `json:"changelog"`
	At        time.Time
}

// MetricSample is one RED/saturation sample overlaid on /metrics.
type MetricSample struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	Value  float64           `json:"value"`
}

// Sink is what the payments store (or a test double) implements.
type Sink interface {
	InsertLog(ctx context.Context, line LogLine) error
	InsertSpan(ctx context.Context, span SpanLine) error
	InsertDeploy(ctx context.Context, d DeployEvent) error
	UpsertMetric(ctx context.Context, m MetricSample) error
	SetFlag(ctx context.Context, name string, enabled bool) error
}

// Bundle is the in-memory telemetry a scenario produces. Useful for tests
// without a database.
type Bundle struct {
	Logs    []LogLine
	Spans   []SpanLine
	Deploys []DeployEvent
	Metrics []MetricSample
	Flags   map[string]bool
}

// Generate builds deterministic telemetry for s without writing it.
func Generate(s Scenario, now time.Time) Bundle {
	rng := RNG(s)
	b := Bundle{Flags: map[string]bool{}}
	gen := &generator{s: s, rng: rng, now: now, b: &b}
	gen.baselineNoise()
	switch s.ID {
	case "pool-exhaustion":
		gen.poolExhaustion()
	case "provider-retry-storm":
		gen.providerRetryStorm()
	case "cache-stampede":
		gen.cacheStampede()
	case "flag-schema-skew":
		gen.flagSchemaSkew()
	default:
		gen.genericFault()
	}
	return b
}

// Apply writes a generated bundle into sink and enables the scenario fault flag.
func Apply(ctx context.Context, sink Sink, s Scenario, now time.Time) error {
	b := Generate(s, now)
	for _, d := range b.Deploys {
		if err := sink.InsertDeploy(ctx, d); err != nil {
			return err
		}
	}
	for _, sp := range b.Spans {
		if err := sink.InsertSpan(ctx, sp); err != nil {
			return err
		}
	}
	for _, l := range b.Logs {
		if err := sink.InsertLog(ctx, l); err != nil {
			return err
		}
	}
	for _, m := range b.Metrics {
		if err := sink.UpsertMetric(ctx, m); err != nil {
			return err
		}
	}
	for name, on := range b.Flags {
		if err := sink.SetFlag(ctx, name, on); err != nil {
			return err
		}
	}
	return sink.SetFlag(ctx, s.Fault, true)
}

type generator struct {
	s   Scenario
	rng *rand.Rand
	now time.Time
	b   *Bundle
}

func (g *generator) baselineNoise() {
	services := estate.Names()
	for i := range 24 {
		svc := services[g.rng.Intn(len(services))]
		trace := fmt.Sprintf("tr-base-%04d", i)
		req := fmt.Sprintf("req-base-%04d", i)
		at := g.now.Add(-time.Duration(g.rng.Intn(45)+5) * time.Minute)
		g.span(svc, "GET /healthz", "ok", "healthy", trace, 2+g.rng.Int63n(8), at)
		g.log(svc, "info", "request completed", trace, req, at)
		g.metric("http_requests_total", map[string]string{"service": svc, "code": "200"}, float64(80+g.rng.Intn(40)))
		g.metric("http_request_duration_ms", map[string]string{"service": svc, "quantile": "0.5"}, float64(20+g.rng.Intn(30)))
	}
	// Correlated-but-not-causal noise that every scenario shares.
	g.metric("kafka_consumer_lag", map[string]string{"group": "settlement", "topic": "payments.events"}, float64(g.rng.Intn(8)))
	g.metric("redis_hit_ratio", map[string]string{"service": "inventory"}, 0.93+g.rng.Float64()*0.04)
}

func (g *generator) poolExhaustion() {
	g.deploy("settlement", "1.4.2", "a3f91c2", "deployed ledger lookup without covering index", g.now.Add(-18*time.Minute))
	g.deploy("inventory", "4.2.1", "b81e002", "tune reserve batch size", g.now.Add(-30*time.Minute)) // red herring
	g.flag("paymentV2", true)                                                                        // red herring from yesterday's change, still on

	for i := range 8 {
		trace := fmt.Sprintf("tr-pool-%04d", i)
		req := fmt.Sprintf("req-pool-%04d", i)
		at := g.now.Add(-time.Duration(12-i) * time.Minute)
		g.span("api-gateway", "POST /v1/checkout", "error", "upstream 502 from checkout", trace, 420+g.rng.Int63n(80), at)
		g.span("checkout", "Checkout.PlaceOrder", "error", "payment-auth unavailable: connection reset", trace, 380+g.rng.Int63n(60), at)
		g.span("payment-auth", "Authorize", "error", "settlement dependency timeout", trace, 300+g.rng.Int63n(40), at)
		g.span("settlement", "Ledger.Write", "error", "connection pool exhausted waiting for lock", trace, 280+g.rng.Int63n(40), at)
		g.log("settlement", "error", "ledger write failed: lock timeout after 5s; pool_wait_ms=4800 pool_in_use=40/40", trace, req, at)
		g.log("settlement", "error", "connection pool exhausted", trace, req, at)
		g.log("payment-auth", "error", "downstream settlement call failed", trace, req, at)
		g.log("checkout", "error", "place order failed: payment authorisation unavailable", trace, req, at)
		g.log("api-gateway", "error", "upstream checkout returned 502", trace, req, at)
		g.log("notifications", "warn", "order.confirmed event missing for checkout retry path", trace, req, at.Add(2*time.Second))
		g.log("inventory", "info", "reserve succeeded", trace, req, at.Add(-time.Second)) // looks fine
	}
	g.metric("http_requests_total", map[string]string{"service": "api-gateway", "code": "502"}, 48)
	g.metric("http_request_duration_ms", map[string]string{"service": "checkout", "quantile": "0.99"}, 2100)
	g.metric("db_pool_in_use", map[string]string{"service": "settlement"}, 40)
	g.metric("db_pool_wait_ms", map[string]string{"service": "settlement", "quantile": "0.99"}, 4800)
	g.metric("kafka_consumer_lag", map[string]string{"group": "settlement", "topic": "payments.events"}, 3) // recovered bump
	g.metric("http_request_duration_ms", map[string]string{"service": "notifications", "quantile": "0.95"}, 900)
}

func (g *generator) providerRetryStorm() {
	g.deploy("settlement", "1.4.1", "9c0ee11", "routine alpine base bump", g.now.Add(-7*time.Hour)) // red herring
	g.deploy("payment-auth", "3.4.0", "e2ab771", "no code change; config reload", g.now.Add(-2*time.Hour))

	for i := range 6 {
		trace := fmt.Sprintf("tr-retry-%04d", i)
		req := fmt.Sprintf("req-retry-%04d", i)
		at := g.now.Add(-time.Duration(10-i) * time.Minute)
		g.span("checkout", "Checkout.PlaceOrder", "error", "saga stuck in authorised", trace, 5200, at)
		g.span("order-saga", "Saga.Capture", "error", "capture timed out after retries", trace, 5000, at)
		g.span("payment-auth", "Capture", "error", "card-network timeout after retry_count=8", trace, 4800, at)
		g.span("payment-auth", "Authorize", "ok", "authorised", trace, 180, at.Add(-2*time.Second))
		g.log("payment-auth", "error", "card-network capture timeout provider=visa-edge p99_ms=3200 retry_count=8 jitter=none", trace, req, at)
		g.log("payment-auth", "warn", "amplifying outbound concurrency due to retries in flight=64", trace, req, at)
		g.log("order-saga", "error", "saga stuck state=authorised reason=capture timeout", trace, req, at)
		g.log("settlement", "info", "consumer healthy lag=2", fmt.Sprintf("tr-noise-%d", i), req, at)
		g.log("inventory", "warn", "stock sync lag_seconds=45", trace, req, at) // red herring
		g.log("settlement", "warn", "schema validation warning from prior incident lookback", "tr-old-poison", "req-old", g.now.Add(-3*24*time.Hour))
	}
	g.metric("payment_capture_timeouts_total", map[string]string{"provider": "visa-edge"}, 22)
	g.metric("saga_stuck_count", map[string]string{}, 6)
	g.metric("settlement_dlq_depth", map[string]string{}, 0)
	g.metric("http_request_duration_ms", map[string]string{"service": "payment-auth", "quantile": "0.99"}, 5100)
	g.metric("card_network_p99_ms", map[string]string{"provider": "visa-edge"}, 3200)
}

func (g *generator) cacheStampede() {
	g.deploy("api-gateway", "1.12.4", "f00d111", "TLS cipher suite refresh", g.now.Add(-8*time.Minute)) // red herring
	g.deploy("payment-auth", "3.4.0", "e2ab771", "unchanged", g.now.Add(-2*time.Hour))
	g.flag("inventoryCacheTTLAggressive", true)

	for i := range 7 {
		trace := fmt.Sprintf("tr-cache-%04d", i)
		req := fmt.Sprintf("req-cache-%04d", i)
		at := g.now.Add(-time.Duration(9-i) * time.Minute)
		g.span("api-gateway", "POST /v1/checkout", "error", "deadline exceeded waiting for checkout", trace, 2200, at)
		g.span("checkout", "Checkout.PlaceOrder", "error", "inventory.reserve slow", trace, 2100, at)
		g.span("inventory", "Reserve", "error", "postgres pool saturated after cache miss storm", trace, 1900, at)
		g.log("inventory", "error", "cache_miss_storm ttl_seconds=5 misses_per_sec=1200 postgres_queue_wait_ms=1500", trace, req, at)
		g.log("inventory", "warn", "redis GET miss key=sku:* ratio=0.97", trace, req, at)
		g.log("checkout", "error", "reserve stock timed out", trace, req, at)
		g.log("notifications", "error", "skipping send; no order.confirmed", trace, req, at)
		g.log("settlement", "info", "inbound lag rising from checkout retries", trace, req, at)
	}
	g.metric("redis_hit_ratio", map[string]string{"service": "inventory"}, 0.03)
	g.metric("db_pool_wait_ms", map[string]string{"service": "inventory", "quantile": "0.99"}, 1500)
	g.metric("http_request_duration_ms", map[string]string{"service": "checkout", "quantile": "0.99"}, 2200)
	g.metric("http_request_duration_ms", map[string]string{"service": "inventory", "quantile": "0.99"}, 1900)
	g.metric("kafka_consumer_lag", map[string]string{"group": "settlement", "topic": "payments.events"}, 40)
}

func (g *generator) flagSchemaSkew() {
	g.deploy("settlement", "1.4.1", "9c0ee11", "routine patch; still schema_version=1", g.now.Add(-3*time.Hour)) // tempting blame
	g.deploy("payment-auth", "3.4.1", "c0ffee7", "emit schema v2 when paymentEventV2 is on", g.now.Add(-40*time.Minute))
	g.flag("paymentEventV2", true)

	for i := range 5 {
		trace := fmt.Sprintf("tr-skew-%04d", i)
		req := fmt.Sprintf("req-skew-%04d", i)
		at := g.now.Add(-time.Duration(8-i) * time.Minute)
		g.span("payment-auth", "Authorize", "ok", "authorised schema_version=2", trace, 90, at)
		g.span("outbox-relay", "Publish", "ok", "published payments.events", trace, 12, at.Add(time.Second))
		g.span("settlement", "Consume", "error", "unsupported schema version=2", trace, 5, at.Add(2*time.Second))
		g.log("payment-auth", "info", "emitting payment event schema_version=2 flag=paymentEventV2", trace, req, at)
		g.log("settlement", "error", "rejecting event: unsupported schema version=2 consumer_schema=1", trace, req, at.Add(2*time.Second))
		g.log("settlement", "error", "moved to DLQ after 3 attempts", trace, req, at.Add(3*time.Second))
		g.log("outbox-relay", "info", "outbox age_ms=40", trace, req, at.Add(time.Second))
		g.log("payment-auth", "info", "visa decline ratio within evening noise", fmt.Sprintf("tr-noise-%d", i), req, at)
		g.log("settlement", "warn", "historic poison message lookback", "tr-old", "req-old", g.now.Add(-8*24*time.Hour))
	}
	g.metric("settlement_dlq_depth", map[string]string{}, 5)
	g.metric("outbox_unpublished", map[string]string{}, 0)
	g.metric("payment_auth_declines_total", map[string]string{"brand": "visa"}, 4)
	g.metric("settlement_inbound_lag", map[string]string{}, 5)
}

func (g *generator) genericFault() {
	g.deploy("settlement", VersionOf("settlement"), "deadbeef", "generic fault seed", g.now.Add(-10*time.Minute))
	trace := "tr-generic-0001"
	g.span("settlement", "Consume", "error", g.s.Fault+" injected", trace, 50, g.now.Add(-5*time.Minute))
	g.log("settlement", "error", g.s.Fault+" injected", trace, "req-generic", g.now.Add(-5*time.Minute))
}

func (g *generator) deploy(service, version, sha, changelog string, at time.Time) {
	g.b.Deploys = append(g.b.Deploys, DeployEvent{
		Service: service, Version: version, CommitSHA: sha, Actor: "ci-bot",
		Status: "success", Changelog: changelog, At: at,
	})
}

func (g *generator) flag(name string, on bool) {
	g.b.Flags[name] = on
}

func (g *generator) log(service, level, msg, trace, req string, at time.Time) {
	body, _ := json.Marshal(map[string]any{
		"msg": msg, "service": service, "level": level,
		"trace_id": trace, "request_id": req, "version": VersionOf(service),
		"ts": at.UTC().Format(time.RFC3339),
	})
	g.b.Logs = append(g.b.Logs, LogLine{
		Service: service, Level: level, Msg: string(body),
		TraceID: trace, RequestID: req, Version: VersionOf(service), At: at,
	})
}

func (g *generator) span(service, name, status, detail, trace string, dur int64, at time.Time) {
	g.b.Spans = append(g.b.Spans, SpanLine{
		TraceID: trace, Service: service, Name: name, Status: status,
		Detail: detail, Duration: dur, At: at,
	})
}

func (g *generator) metric(name string, labels map[string]string, value float64) {
	g.b.Metrics = append(g.b.Metrics, MetricSample{Name: name, Labels: labels, Value: value})
}

// NewTraceID is a helper for callers that want a UUID-shaped id.
func NewTraceID() string {
	return "tr-" + uuid.NewString()
}
