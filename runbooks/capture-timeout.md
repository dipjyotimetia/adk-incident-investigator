# Capture timeout and out-of-order sagas

**Alerts:** `SagaStuck`, `PaymentCaptureTimeouts`

**Evidence**

- Saga state `stuck` with detail `capture timed out`, or a capture that ran before authorise when `outOfOrderEvents` is on
- `payment_capture_timeouts_total` increasing
- No DLQ growth, which separates this from a poison message

**Action:** `run-saga-compensation`

```json
{"reason":"capture timeout","order_id":"<order>"}
```

Compensation writes a void ledger row and marks the saga `compensated`. It does not capture the payment.

`outOfOrderEvents` uses the same action with reason `capture before authorise`.
