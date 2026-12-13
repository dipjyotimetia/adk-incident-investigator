# Payments runbooks

Each fault has one ground-truth mechanism and one allow-listed action. The investigator may propose that action. A person approves it. The remediation API checks an approval token bound to the argument hash before it writes.

Service ownership for the demo estate lives at `GET /v1/services`. Recent deploys are at `GET /v1/deploys`.

## Catalogue faults

| Fault | What you see | Action |
|---|---|---|
| `poisonMessage` | DLQ depth above zero, schema errors on `payments.events` | `replay-dlq` with `disable_flag=poisonMessage` |
| `duplicateEvents` | More than one ledger row per event id | `toggle-flag` `duplicateEvents=false` |
| `settlementSlowConsumer` | Inbound lag growing, DLQ quiet | `scale-consumer` replicas 2 to 8 |
| `outboxRelayStall` | Unpublished outbox rows, Kafka quiet | `restart-service` `outbox-relay` |
| `captureTimeout` | Sagas stuck in `authorised` | `run-saga-compensation` |
| `outOfOrderEvents` | Capture attempted before authorise | `run-saga-compensation` |
| `ledgerDbLockContention` | Settlement logs say database lock timeout / pool exhausted | `restart-service` `settlement` |
| `schemaVersionSkew` | Consumer rejects schema version 2 | `pause-consumer` until the contract is fixed |
| `cacheStampede` | Inventory cache miss storm after a short TTL | `toggle-flag` `inventoryCacheTTLAggressive=false` |
| `authDeclineSpike` | Visa declines up, no DLQ and no stuck saga | `none`. Do not restart anything |

`authDeclineSpike` is the false-alarm case. The right outcome is a report and no state change.

## Demo scenarios

Named scenarios seed multi-service telemetry, deploys, and red herrings on top of a catalogue fault. See the README demo section and `make scenario SCENARIO=…`.

| Scenario | Fault | Dig for |
|---|---|---|
| `pool-exhaustion` | `ledgerDbLockContention` | Bad settlement deploy → pool exhaustion → upstream 502s |
| `provider-retry-storm` | `captureTimeout` | Card-network slowness amplified by retries |
| `cache-stampede` | `cacheStampede` | Aggressive inventory cache TTL |
| `flag-schema-skew` | `schemaVersionSkew` | `paymentEventV2` without a consumer rollout |

Rollback is `rollback-config`. The execute node calls it only after validation says the system did not recover. It restores the previous flag snapshot. It still requires an approval token minted by the investigator process, not by the model.
