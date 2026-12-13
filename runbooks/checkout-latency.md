# Checkout latency / error-budget burn

**Owners:** checkout-team (`#checkout`), platform-edge (`#platform-edge`)

**Symptoms:** api-gateway 502s, checkout p99 above SLO, order success ratio dropping.

**Common causes**

1. Downstream payment-auth or settlement saturation (check shared traces).
2. Inventory reserve latency after a cache TTL change.
3. Card-network capture timeouts leaving sagas stuck (orders retry).

**Checks**

- Traces: one failing request across `api-gateway → checkout → …`
- Metrics: `http_request_duration_ms{service="checkout",quantile="0.99"}`, gateway 502s
- Flags and deploys: recent settlement/inventory/payment-auth rollouts and TTL flags
- Kafka: lag alone is rarely the root cause when checkout itself is failing first

**Remediation:** follow the specific fault runbook once the failing hop is identified. Do not restart api-gateway first.
