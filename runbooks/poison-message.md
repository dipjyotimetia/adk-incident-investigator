# Poison message

**Alert:** `SettlementDLQDepth`

**Evidence to cite**

- `settlement_dlq_depth` greater than zero
- Settlement logs containing `schema validation failed`
- A trace whose span `settlement/settle` has status `error`
- Flag `poisonMessage` enabled
- Kafka view `dlq_depth` greater than zero

**Do not**

- Scale the consumer. A poison record fails again on every replica.
- Replay while the flag is still on. The record returns to the DLQ.

**Action:** `replay-dlq`

```json
{"topic":"payments.dlq","disable_flag":"poisonMessage"}
```

The API turns the flag off, then copies dead letters back onto the inbound table. Confirm `settlement_dlq_depth` returns to zero and new ledger rows appear for the replayed event ids.

**If it does not recover:** `rollback-config` restores the flag snapshot taken before the apply.
