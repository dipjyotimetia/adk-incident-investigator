# Consumer lag

**Alert:** `SettlementConsumerLag`

**Evidence:** `settlement_inbound_lag` climbing, DLQ depth staying at zero, flag `settlementSlowConsumer` enabled.

**Action:** `scale-consumer` with `service=settlement` and `replicas` from 1 to 8.

Do not use this action for a poison message. Lag caused by retries of a bad record shows up as DLQ depth, and the runbook for that is `poison-message.md`.
