# Settlement connection-pool exhaustion

**Owner:** payments-ledger (`#payments-ledger`)  
**Fault:** `ledgerDbLockContention`

**Evidence:** settlement deploy (for example 1.4.2 / commit `a3f91c2`) precedes lock-timeout and `connection pool exhausted` logs. Traces cascade `api-gateway → checkout → payment-auth → settlement`. `db_pool_in_use` saturates.

**Red herrings:** earlier inventory deploy, elevated notifications latency, `paymentV2` left enabled from yesterday, brief Kafka lag that already recovered.

**Action:** `restart-service` with `{"service":"settlement"}`. In this demo that clears the lock-contention fault flag.
