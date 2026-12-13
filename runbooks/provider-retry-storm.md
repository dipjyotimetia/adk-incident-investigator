# Card-network capture retry storm

**Owner:** payments-core (`#payments-core`)  
**Fault:** `captureTimeout`

**Evidence:** payment-auth logs cite `card-network` timeout with high `retry_count` and no jitter; authorise spans succeed while capture spans time out; `saga_stuck_count` rises; DLQ stays flat.

**Red herrings:** overnight settlement restart, historic schema warning in the lookback, inventory stock-sync lag.

**Action:** `run-saga-compensation` with `{"reason":"capture timeout"}`, then clear the fault flag through remediation if it remains on.
