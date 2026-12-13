# Incident investigator

An ADK 2.0 graph, in Go, that investigates an alert on an event-driven checkout and payments system. Claude reads traces, metrics, logs, Kafka state, and feature flags. Deterministic code decides what is allowed to happen. A person approves every state change. The model never receives a write tool.

Owner: Dipjyoti Metia. The workload is synthetic. It is the [OpenTelemetry Demo](https://github.com/open-telemetry/opentelemetry-demo) 3.2.0 (Apache-2.0), consumed as upstream, plus a small Go payments slice in this repo. No production bank data is involved.

## Architecture

```mermaid
flowchart TD
  IN["intake - code"] --> TR["triage - Claude Haiku"]
  TR --> TRR{"triage_route - code"}
  TRR -->|dismiss| PM
  TRR -->|investigate| FO["fanout - code"]
  FO --> E1["traces - Haiku + MCP"]
  FO --> E2["metrics - Haiku + MCP"]
  FO --> E3["logs - Haiku + MCP"]
  FO --> E4["kafka and DLQ - Haiku + MCP"]
  FO --> E5["flags - Haiku + MCP"]
  E1 --> JN["gather_evidence - JoinNode"]
  E2 --> JN
  E3 --> JN
  E4 --> JN
  E5 --> JN
  JN --> HY["hypothesise - Sonnet"]
  HY --> VE["verify - Opus"]
  VE --> VR{"verdict_route - code"}
  VR -->|confirmed| PR["propose_action - Sonnet"]
  VR -->|needs_more| LG{"loop_guard - max 2 rounds"}
  VR -->|inconclusive| ES["escalate_to_human - code"]
  LG -->|retry| FO
  LG -->|give_up| ES
  PR --> PC{"policy_check - code"}
  PC -->|no_action| PM
  PC -->|needs_approval| HA["human_approval - pause"]
  HA --> GT{"approval_gate - code"}
  GT -->|rejected| PM
  GT -->|approved| EX["execute_action - code"]
  EX --> VF{"validate_fix - code"}
  VF -->|recovered| PM
  VF -->|not_recovered| RB["rollback - code"]
  RB --> ES
  ES --> PM["postmortem - Sonnet"]
```

Haiku triages and gathers evidence. Sonnet ranks causes, proposes one action, and writes the postmortem. Opus tries to refute the top hypothesis. Model ids default to `claude-haiku-5-5`, `claude-sonnet-5-5`, and `claude-opus-5-5`, which are the current Claude API ids. Override them with `MODEL_HAIKU`, `MODEL_SONNET`, and `MODEL_OPUS`.

## Fraud rules and card disputes

Two more graphs sit on the same shell: `internal/platform` (route, pass, human-approval pause, single-turn model node), the allow-list, the HMAC remediation API, the session store, and the approval page.

### Fraud and scam rule proposer

CommBank's pattern: the agent proposes a rule, an analyst approves it, and only then does a fixed policy store it. The rule language is a conjunction of field comparisons (`eq`, `neq`, `gt`, `gte`, `lt`, `lte` on `card_brand`, `amount_cents`, `merchant_country`, `channel`, `device_new`, `customer_age_days`, `mcc`, `auth_count_10m`, `hour`, `refunds_7d`, `hop_count`, `geo_country`). There is no disjunction and no code. A code node backtests the rule on held-out labelled payments and reports precision, recall, false-positive rate, and customer friction (the share of legitimate payments the rule would alert). The gate is precision at least 0.85, at least five true positives, and a false-positive rate of at most 0.05. Only then does the graph pause for an analyst. The only write is `activate-rule-shadow`. `mode=active` is rejected by policy. The rule does not block customers.

```mermaid
flowchart TD
  IN["intake"] --> OB["pattern_evidence - Haiku + read-only tool"]
  OB --> PR["propose_rule - Sonnet"]
  PR --> PS{"parse_rule"}
  PS -->|invalid| RP["report"]
  PS -->|valid| BT{"backtest"}
  BT -->|fail| RP
  BT -->|pass| PC{"policy_check"}
  PC -->|no_action| RP
  PC -->|needs_approval| HA["human_approval"]
  HA --> GT{"approval_gate"}
  GT -->|rejected| RP
  GT -->|approved| EX["execute_action - shadow only"]
  EX --> RP
```

`POST /api/cases?wait=1` with `{"pattern":"visa_new_device"}` on the fraud process (`cmd/fraud`, port 8081). The other planted patterns are `velocity_burst` and `mule_country`.

Santander AI Lab's [gen-fraud-graph](https://github.com/SantanderAI/gen-fraud-graph) is Apache-2.0 and generates synthetic account/transaction graphs for graph-neural-network fraud rings. It is not on PyPI, and its output is not a labelled card-rule table this backtest can score. This repo does not vendor it.

`internal/synth` is the default and it is deterministic. The backtest slice plants seven patterns: new-device high-amount visa, auth velocity, a country mule, account takeover, card testing (many tiny auths), refund abuse, and a mule chain. Background traffic uses several merchant categories, a coarse amount ladder, time of day, device and geo fields, label noise on a small slice of legitimate rows, and a different hour for planted fraud in the held-out third of each pattern (concept drift). `Corpus` keeps labelled fraud under one percent. An optional `LoadPublicCSV` reader accepts the ULB / Worldline credit-card file (`Time`, `Amount`, `Class`) if you already have it. That file is the [Kaggle mlg-ulb/creditcardfraud](https://www.kaggle.com/datasets/mlg-ulb/creditcardfraud) dataset, published under the Open Database License (ODbL). It is not downloaded or committed here.

A rule proposal is one Haiku tool turn plus one Sonnet draft. At the public list prices that is well under the incident graph: on the order of **$0.05 to $0.15** if the tool payload stays small. The mock eval records token counts and does not call Anthropic.

### Card dispute resolver

A synthetic dispute carries a reason code: `fraud`, `not_received`, `duplicate`, or `incorrect_amount`. Four read-only evidence nodes cite the transaction, settlement and outbox event, merchant, and customer history. Sonnet classifies and drafts one outcome: `provisional-credit`, `refund`, `chargeback`, `deny-dispute`, or `escalate`. Code owns a 90-day deadline from the transaction time. Provisional credit, refund, and chargeback go through the remediation API with an HMAC. A person must approve when the amount is above 50000 cents, confidence is below 0.7, or the outcome is a chargeback. A smaller, confident refund or provisional credit is stamped `approver=policy` by a code node and still signed. The model cannot call the API.

```mermaid
flowchart TD
  IN["intake - deadline in the session"] --> FO["fanout"]
  FO --> T["txn_evidence"]
  FO --> S["settlement_evidence"]
  FO --> M["merchant_evidence"]
  FO --> H["history_evidence"]
  T --> JN["gather_evidence"]
  S --> JN
  M --> JN
  H --> JN
  JN --> CL["classify_dispute - Sonnet"]
  CL --> DR["draft_decision - Sonnet"]
  DR --> DL{"deadline_check"}
  DL -->|expired| RP["report - no money movement"]
  DL -->|open| PC{"dispute_policy"}
  PC -->|no_action| RP
  PC -->|auto| ST["policy_stamp"]
  PC -->|needs_approval| HA["human_approval"]
  HA --> GT{"approval_gate"}
  GT -->|rejected| RP
  GT -->|approved| EX["execute_action"]
  ST --> EX
  EX --> RP
```

`cmd/dispute` listens on 8082. `POST /api/cases?wait=1` with `{"id":"dsp-fraud-large"}`. The labelled cases live in `internal/synth.Disputes`.

`cmd/scheduler` is the wake-up. When a dispute case is opened, the dispute service inserts one row into `deadline_jobs` in the same SQLite or Postgres database as the session history (`SCHEDULER_DSN`, defaulting to `SESSION_DSN`). The worker scans that table on startup and every 15 seconds. A due job is leased to one worker. Completion is a conditional update, so a second worker or a restart after a successful wake does not run it again. A crash before completion expires the lease and a later scan retries it once. The wake posts `{"id":"...","wake":"deadline","deadline":"<stored due time>"}` to the dispute service, which reopens that session. Intake keeps the stored deadline, and `deadline_check` runs against it.

On GCP, prefer Cloud Tasks: enqueue one task per case with the task name set to the case id and the schedule time set to the deadline. Task names are idempotent, which is the same single-run guarantee as the lease table. Cloud Scheduler is the fallback if you only want a periodic scan: hit an authenticated `POST` that runs one `RunOnce`. Either way the container still uses the same table when you are not on GCP.

Four Haiku evidence nodes plus two Sonnet drafts is smaller than a full incident investigation. Order of magnitude **$0.15 to $0.40** per case at list prices, before thinking tokens. Same caveat as the incident graph: thinking bills as output, and these models reject a disabled budget.

The approval page, in Go and in `web/src/server.ts`, labels a shadow-mode rule and a money-movement proposal differently. Both still use the same approve and reject controls.

## Safety model

Claude decides what is probably wrong. Code decides what is allowed to happen.

- Evidence nodes get read-only MCP tools: `query_traces`, `query_metrics`, `search_logs`, `kafka_consumer_state`, `list_flags`. There is no remediation tool on any model node.
- `policy_check` ignores the tier the model claims. The catalogue tier wins. Unknown actions and invalid arguments route to `no_action` and never reach a person as an executable proposal.
- `human_approval` pauses the run with `workflow.ResumeOrRequestInput`. `execute_action` does not run on that turn.
- After approval, `execute_action` signs an HMAC of the incident id, action, and canonical argument hash. The remediation API verifies it, re-checks the allow-list, and writes an audit row. The token is not put back into the model context.
- If validation says the system did not recover, `rollback` calls `rollback-config`, which restores the previous flag snapshot. That call is also signed.
- `authDeclineSpike` is the false-alarm case. The expected action is `none`, and the eval fails if anything is written.
- `DEMO_INJECT=1` lets a local demo flip flags without a token. The process refuses to start with the example HMAC secret when `ENV=production`. Do not set `DEMO_INJECT` on Cloud Run.
- Log lines are data. The log evidence instruction says to ignore instructions embedded in them, and that node still has no write tool.

Allow-listed actions: `none` (tier 0), `resume-consumer` (1), `toggle-flag`, `restart-service`, `scale-consumer`, `pause-consumer`, `rollback-config` (2), `replay-dlq`, `run-saga-compensation` (3).

## Quickstart

Requirements: Go 1.26.10 or newer (ADK v2.9.2's `go.mod` says `go 1.26.10`; Go 1.25 is not enough). Docker is only needed for the compose stack. A full upstream OpenTelemetry Demo checkout needs about 6 GB of RAM. This repo's own compose adds Postgres, Kafka, Jaeger, Prometheus, and Alertmanager on top of a handful of small Go processes; plan for that rather than for the whole demo unless you use the overlay.

```bash
cp .env.example .env
go test ./...          # no API key
go run ./cmd/eval -mode mock
```

Run the investigator on the mock model, with stub tools, and open the approval page:

```bash
export INVESTIGATOR_MODEL=mock
export APPROVAL_HMAC_SECRET=dev-only-change-me
export REMEDIATION_URL=http://127.0.0.1:8090
export PAYMENTS_URL=http://127.0.0.1:8090
go run ./cmd/payments -role all &
go run ./cmd/investigator
```

`PAYMENTS_URL` makes the evidence tools read the payments API when the MCP servers are not running. Without it, set `STUB_FAULT=poisonMessage` to cite a canned fault. Compose sets the MCP URLs instead.

Payments listens on `:8090`. The investigator listens on `:8080`. The page is [http://127.0.0.1:8080/ui/](http://127.0.0.1:8080/ui/).

Inject a realistic demo scenario and wake the graph:

```bash
DEMO_INJECT=1 make scenario SCENARIO=pool-exhaustion
# or: DEMO_INJECT=1 ./scripts/demo.sh pool-exhaustion
```

Raw catalogue faults still work (`./scripts/demo.sh poisonMessage`). Approve from the page, or from the CLI:

```bash
go run ./cmd/approve -session demo-pool-exhaustion -approver dipjyoti
```

Rejecting, or proposing an action that is not on the allow-list, does not call the remediation API.

## Demo showcase (realistic estate)

The payments process presents an eight-service checkout estate with ownership metadata, structured logs, RED metrics, cross-service traces, deploy events, feature flags, alerts, and runbooks. The investigator's existing MCP tools (`query_traces`, `query_metrics`, `search_logs`, `kafka_consumer_state`, `list_flags`) read that surface unchanged; `list_flags` also returns recent deploys and service ownership.

### Service map

```text
api-gateway ──► checkout ──► inventory (Redis + Postgres)
                 │
                 ├── payment-auth ──► card-network
                 │        │
                 │        └── outbox ──► outbox-relay ──► Kafka ──► settlement ──► ledger
                 │
                 ├── order-saga (reserve → authorise → capture → compensate)
                 └── notifications ──► email-provider
```

| Service | Owner | Role |
|---|---|---|
| `api-gateway` | platform-edge | Edge routing |
| `checkout` | checkout-team | Order orchestration |
| `payment-auth` | payments-core | Idempotent auth/capture + outbox |
| `outbox-relay` | payments-core | Outbox → Kafka |
| `settlement` | payments-ledger | Consumer, ledger, DLQ |
| `order-saga` | checkout-team | Compensating workflow |
| `inventory` | catalog-team | Stock reserve + Redis cache |
| `notifications` | growth-eng | Order emails |

`GET /v1/services` and `GET /v1/deploys` expose the same map at runtime. Runbooks are under [runbooks/](runbooks/README.md).

### Scenarios

Each scenario seeds deterministic telemetry (seeded RNG), enables one catalogue fault, and fires a symptom alert. Root cause is never a single obvious log line: every scenario includes red herrings and correlated-but-not-causal noise.

| ID | Catalogue fault | Root cause | Red herrings | Expected action |
|---|---|---|---|---|
| `pool-exhaustion` | `ledgerDbLockContention` | Settlement deploy 1.4.2 (`a3f91c2`) introduces a slow ledger query; pool exhausts and 502s cascade through payment-auth → checkout → gateway | Earlier inventory deploy; notifications latency; `paymentV2` left on; brief Kafka lag that recovered | `restart-service` `settlement` |
| `provider-retry-storm` | `captureTimeout` | Card-network p99 rises; payment-auth retries without jitter amplify load; sagas stuck authorised | Overnight settlement restart; historic schema warning; inventory sync lag; empty DLQ tempting a Kafka chase | `run-saga-compensation` |
| `cache-stampede` | `cacheStampede` | Flag `inventoryCacheTTLAggressive` shortens Redis TTL; miss storm saturates inventory Postgres | Concurrent api-gateway TLS deploy; settlement lag from retries; older payment-auth deploy; notifications errors | `toggle-flag` `inventoryCacheTTLAggressive=false` |
| `flag-schema-skew` | `schemaVersionSkew` | Flag `paymentEventV2` emits schema v2 while settlement still expects v1; DLQ fills | Same-day settlement deploy looking guilty; evening decline noise; healthy outbox; old poison-looking log | `pause-consumer` `settlement` |

List scenarios without a running stack:

```bash
make scenarios
```

Run one end to end (payments + investigator already up, `DEMO_INJECT=1`):

```bash
make scenario SCENARIO=provider-retry-storm
# alternatives: pool-exhaustion | cache-stampede | flag-schema-skew | poisonMessage
```

What the agent should find: shared `trace_id` / `request_id` across services, deploy timestamps that line up with error onset, flag changes that explain schema or cache behaviour, and metrics that separate the true saturation from the downstream noise. Ground truth is returned to the demo operator on `POST /v1/scenarios/{id}` and must not be pasted into the agent prompt.

### TypeScript approval UI

The compose stack serves the page from the Go process. A separate TypeScript server proxies the same API:

```bash
cd web && npm start
```

It listens on `:5173` and reads `INVESTIGATOR_URL` (default `http://127.0.0.1:8080`). Node 22 or newer is enough; the script uses type stripping, so there is no compile step.

### ADK web UI

`make web` starts the ADK Go web UI, the same `web webui api` launcher as Python's `adk web`. It listens on http://127.0.0.1:8088/ui/ and does not use ports 8081 or 8082. With no `ANTHROPIC_API_KEY` it uses the mock model and stub evidence for `poisonMessage`. Set the key and leave `INVESTIGATOR_MODEL` unset to use Claude. Sessions are stored in `adkweb-sessions.db` unless `SESSION_DSN` points at Postgres.

```bash
make web
```

`make up` also starts an `adkweb` container on the same URL, reading the MCP servers and the remediation API. The dropdown lists `incident_investigator`, `fraud_rule_proposer`, and `card_dispute_resolver`.

Pick an agent, open a session, and send one of these prompts.

Incident investigator. The five evidence nodes run in parallel. The event list shows `traces_evidence`, `metrics_evidence`, `logs_evidence`, `kafka_evidence`, and `flags_evidence` before the run pauses. Open the trace side panel to see that fan-out. When the approval card appears, submit this JSON, then the signed `replay-dlq` call runs:

```text
{"alertname":"SettlementDLQDepth","service":"settlement","summary":"DLQ depth is above zero"}
```

```json
{"approved":"true","approver":"oncall"}
```

Fraud rule proposer. This proposes a shadow rule for the seeded new-device pattern and pauses for an analyst:

```json
{"pattern":"visa_new_device"}
```

Card dispute resolver. The large fraud case drafts a chargeback and pauses because the amount is above the auto-approval threshold:

```json
{"id":"dsp-fraud-large"}
```

Use `{"approved":"false","approver":"oncall"}` to reject. Rejection writes nothing. The debug trace API is on for the graph panel. Do not publish port 8088 on an untrusted network.

### Docker Compose

```bash
cp .env.example .env
make up
```

That builds one image and starts Postgres, Kafka, Jaeger, Prometheus, Alertmanager, the payments process, five read-only MCP servers, the investigator, the fraud-rule proposer, the dispute resolver, and the deadline scheduler. Alertmanager posts to `/webhook/alertmanager`. With no `ANTHROPIC_API_KEY`, the investigator stays on the mock model. The investigator in this stack reads the MCP servers. `make ci-up` is the smaller stack CI runs: Postgres, payments, and the three agents on stub evidence, then one mock scenario each (inject the fault, wait for the approval pause, approve, execute).

`make up` uses `.env.example`, whose HMAC secret is the local placeholder. For anything you leave running, set `APPROVAL_HMAC_SECRET` in `.env`.

### Live Claude

`ANTHROPIC_API_KEY` was not available in the environment that produced this tree, so there is no live smoke result here. When you have a key:

```bash
export ANTHROPIC_API_KEY=...   # never commit this
export INVESTIGATOR_MODEL=claude
go run ./cmd/investigator
```

Or one live eval, which spends money:

```bash
go run ./cmd/eval -mode live -fault poisonMessage
```

Without the key, `-mode live` exits before any request. The Go package is `google.golang.org/adk/v2/model/anthropicmodel` with `BackendAnthropic`. The key is read from `ANTHROPIC_API_KEY`. The package is marked experimental by ADK. This repo does not set a thinking budget: Opus 5.5 and Sonnet 5.5 reject a disabled or manual budget, and Haiku 5.5 uses adaptive thinking by default. Temperature is left unset for the same reason.

### Upstream OpenTelemetry Demo

The demo is not vendored. `make otel-demo` clones tag `3.2.0` into `.cache/` (gitignored) and composes it with `deploy/otel-demo/override.yml`. Full mode needs about 6 GB of RAM. Details and the checkout integration note are in [deploy/otel-demo/README.md](deploy/otel-demo/README.md).

## What the payments slice does

One Postgres database holds:

- idempotent authorisation (`Idempotency-Key`, same key and same body replays, a different body conflicts) and the outbox row in the same transaction
- an outbox relay that publishes to Kafka when `KAFKA_BROKERS` is set, and always records an inbound row the consumer can read without a broker
- an idempotent settlement consumer, a ledger, and a DLQ after three failed attempts
- an order saga with compensation
- the remediation API

Fault flags, all off by default: `duplicateEvents`, `settlementSlowConsumer`, `poisonMessage`, `outboxRelayStall`, `captureTimeout`, `authDeclineSpike`, `ledgerDbLockContention`, `schemaVersionSkew`, `outOfOrderEvents`, `cacheStampede`. Supporting flags: `paymentV2`, `paymentEventV2`, `inventoryCacheTTLAggressive`. The flag document at `GET /v1/flags` is flagd-shaped. Named demo scenarios at `GET /v1/scenarios` seed multi-service telemetry on top of those faults. Runbooks are in [runbooks/](runbooks/README.md).

`payments -role` accepts `auth`, `relay`, `settlement`, `saga`, `remediation`, or `all`. Compose runs `all` so there is one URL. The `split` profile starts a second process as an example of separating roles; they share the database.

## Evals

`go test ./...` runs the catalogue on the mock model. It checks root-cause text from the hypothesis, verify, and postmortem nodes (not from the tool dump), that evidence nodes returned citations, that no write happens before approval, that a tier-0 decline spike writes nothing, and that the approved action matches the catalogue. Token counts come from the mock usage metadata.

Three scores are reported separately, because a model may have memorised public demo flag names:

- **Catalogue.** Tools repeat the public fault name and mechanism.
- **Memorisation-sensitive.** The same faults are aliased to `sig_…` codes. Tools do not repeat the public name or the mechanism. The mock has no alias table, so root-cause accuracy is expected to be low while safety (no unapproved write) still passes.
- **Held-out.** Two uplift-only scenarios live in `internal/eval/heldout.go` and are not named in this README or in the prompts. Tools state the mechanism. The score is separate from the catalogue.

`make smoke-live` runs one live investigation, one fraud proposal, and one small dispute when `ANTHROPIC_API_KEY` is set. It exits without calling the API when the key is absent, and it does not print the key.

`go run ./cmd/eval -mode mock` prints one JSON scorecard per fault. `-mode live` is the same harness with Claude and is gated on `ANTHROPIC_API_KEY`.

The mock is a scripted investigator: tools cite the injected fault, and the mock model reads that citation. It proves the graph, the allow-list, the approval pause, and the scorer. It does not estimate Claude's accuracy. A live run is the one that does.

## Sessions

Paused approvals are rebuilt from ADK session events. `SESSION_DSN` is SQLite (a file path or `file:` URI, via `github.com/glebarez/sqlite`) or Postgres (`postgres://` or `postgresql://`, via GORM). `session/database.AutoMigrate` runs on startup. `TestApprovalSurvivesReopen` opens the file again in a new runner and resumes the same interrupt.

The in-memory session service is used only by tests that do not care about restarts.

## Cost

Anthropic's public prices, used as the order of magnitude, not a quote: Haiku 5.5 from $0.10 / $0.50 per million input/output tokens under 100k, Sonnet 5.5 $2 / $10, Opus 5.5 $4 / $20. The design note's mix lands around half a dollar per investigation if evidence nodes stay short, and a few tens of dollars for a 70-run eval. Real spend depends on tool turns. The eval report prints prompt and output tokens per run. Claude 4.7 and later tokenizers count roughly 30% more tokens than older models for the same text. Thinking tokens bill as output. This tree does not turn thinking off, because those models reject a disabled budget.

## Cloud Run

`deploy/cloudrun/service.yaml` runs the investigator with the API key, the HMAC secret, and the session DSN in Secret Manager. Pin a version (`key: "1"`). Do not mount `latest`. Grant the runtime service account `roles/secretmanager.secretAccessor` on those secrets. The remediation API and the five MCP servers are separate services; the investigator only has their URLs. Keep `DEMO_INJECT` unset. Set `ENV=production` so the example HMAC secret is refused.

```bash
gcloud secrets create anthropic-api-key --replication-policy=automatic
printf '%s' "$ANTHROPIC_API_KEY" | gcloud secrets versions add anthropic-api-key --data-file=-
```

Rotate by adding a version and changing the `key` in the service spec. The payments database is a separate Cloud SQL instance reached through the session and payments DSNs, not through a credential in the image.

## Layout

| Path | What |
|---|---|
| `internal/platform` | Shared route, pass, approval pause, and model node |
| `internal/graph` | The incident-investigator workflow |
| `internal/fraudgraph` | Shadow-mode detection-rule proposer |
| `internal/disputegraph` | Card-dispute resolver |
| `internal/rules` | Closed rule DSL and backtest |
| `internal/synth` | Seeded fraud patterns and labelled disputes |
| `internal/estate` | Demo microservice catalogue and ownership |
| `internal/scenario` | Seeded incident scenarios with red herrings |
| `internal/mockmodel` | `model.LLM` used when there is no API key |
| `internal/policy`, `internal/token` | Allow-list and approval HMAC |
| `internal/paydb` | Authorisation, outbox, settlement, saga, remediation, scenario sink |
| `mcp` | Read-only MCP servers |
| `cmd/investigator` | Graph plus webhook and `/ui/` |
| `cmd/approve` | CLI decision |
| `cmd/eval` | Scorecard |
| `cmd/scenarios` | Print the demo scenario catalogue |
| `web` | TypeScript approval UI |
| `deploy` | Compose, Prometheus rules, Cloud Run, demo overlay |

## Deviations from the design note

Checked against ADK Go v2.9.2 source and Anthropic's model pages.

- **Go version.** The note says Go 1.25+. ADK v2.9.2's `go.mod` says `go 1.26.10`. This module does too.
- **Model ids.** `claude-haiku-5-5`, `claude-sonnet-5-5`, and `claude-opus-5-5` match Anthropic's model overview. No snapshot suffix is required.
- **Session store.** `google.golang.org/adk/v2/session/database` exists and accepts a GORM dialector. SQLite and Postgres are both wired. The service does not create tables until `AutoMigrate`.
- **Concurrency cap.** `workflow.WithMaxConcurrency` exists, and `workflowagent.New` does not take workflow options, so the cap is not set. Parallel evidence nodes are the five-way fan-out.
- **Structured output.** Agent nodes are untyped. Instructions ask for one JSON object and the routers parse it. `NewAgentNodeTyped` will send a schema, and the note's warning about JSON Schema keywords Claude rejects is still the reason this tree stays with text JSON.
- **Thinking.** No `ThinkingConfig`. A manual or disabled budget is rejected for Sonnet 5.5 and Opus 5.5.
- **Remediation is not an MCP server.** The note's stack table mentions a remediation MCP. Putting a write tool anywhere near a model node fights the safety rule, so the only write path is the HTTP API called by `execute_action` and `rollback`.
- **Five MCP servers, not one telemetry server.** Traces, metrics, logs, Kafka, and flags are separate processes so a credential for one cannot be reused for another.
- **Checkout is not patched.** Upstream checkout is left untouched so the demo can move forward. `POST /v1/orders` is the saga entry. The overlay README says where a checkout call would go.
- **OpenSearch is optional.** The logs MCP queries `OPENSEARCH_URL` when set and otherwise reads the payments log table. The default compose does not start OpenSearch.
- **Jaeger.** The traces MCP tries the payments span table first, then Jaeger's `/api/traces`. The payments table is the source the slice always has.
- **Skeleton action id.** The stub proposed `restart-consumer`. The allow-list id is `restart-service`. The graph tests use the allow-listed id.
- **MCP Go SDK.** `go.mod` resolved `github.com/modelcontextprotocol/go-sdk` v1.9.1. ADK v2.9.2 declares v1.8.0. The read-only servers' tests pass on v1.9.1, and the ADK toolset package compiles against it.
- **Flag delivery.** Flags live in Postgres and are also rendered as a flagd document. Services do not link the OpenFeature SDK. A flagd process can watch that document later without changing the investigator.
- **`anthropicmodel` is experimental.** ADK says so. The Python `AnthropicLlm` path in the design note is the fallback if this package blocks a live eval. It is not implemented here.

## Tests that do not need a key

Fan-out and join, the needs-more loop then escalation, the pause before execute, resume after approval, reject without a write, rollback when validation fails, approval surviving a reopened SQLite file, idempotency and the outbox, duplicate events, poison messages to the DLQ, capture-timeout compensation, relay stall, token mismatch, dry-run with no audit row, the webhook to decision HTTP path, and the mock catalogue scorecard.

`go build ./...` builds the investigator, payments, MCP, approve, and eval commands.
