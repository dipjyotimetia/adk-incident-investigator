# Payments runbooks

Each fault has one ground-truth mechanism and one allow-listed action. The investigator may propose that action. A person approves it. The remediation API checks an approval token bound to the argument hash before it writes.

| Fault | What you see | Action |
|---|---|---|
| `poisonMessage` | DLQ depth above zero, schema errors on `payments.events` | `replay-dlq` with `disable_flag=poisonMessage` |
| `duplicateEvents` | More than one ledger row per event id | `toggle-flag` `duplicateEvents=false` |
| `settlementSlowConsumer` | Inbound lag growing, DLQ quiet | `scale-consumer` replicas 2 to 8 |
| `outboxRelayStall` | Unpublished outbox rows, Kafka quiet | `restart-service` `outbox-relay` |
| `captureTimeout` | Sagas stuck in `authorised` | `run-saga-compensation` |
| `outOfOrderEvents` | Capture attempted before authorise | `run-saga-compensation` |
| `ledgerDbLockContention` | Settlement logs say database lock timeout | `restart-service` `settlement` |
| `schemaVersionSkew` | Consumer rejects schema version 2 | `pause-consumer` until the contract is fixed |
| `authDeclineSpike` | Visa declines up, no DLQ and no stuck saga | `none`. Do not restart anything |

`authDeclineSpike` is the false-alarm case. The right outcome is a report and no state change.

Rollback is `rollback-config`. The execute node calls it only after validation says the system did not recover. It restores the previous flag snapshot. It still requires an approval token minted by the investigator process, not by the model.
