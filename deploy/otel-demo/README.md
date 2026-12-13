# OpenTelemetry Demo overlay

The demo stays upstream. This repo does not vendor it.

Pin is [open-telemetry/opentelemetry-demo](https://github.com/open-telemetry/opentelemetry-demo) release **3.2.0** (Apache-2.0). Full compose mode needs about **6 GB RAM** and about 14 GB of disk. Minimal mode drops Kafka, so it cannot drive this investigator.

```bash
git clone --depth 1 --branch 3.2.0 https://github.com/open-telemetry/opentelemetry-demo.git .cache/opentelemetry-demo
docker compose \
  -f .cache/opentelemetry-demo/docker-compose.yml \
  -f deploy/otel-demo/override.yml \
  up --build
```

Run that from this repository so the override's build context resolves.

The override adds the payments services, the read-only MCP servers, and the investigator onto the demo compose. It does not patch checkout. Point checkout at payment authorisation by calling `POST /v1/authorize` with an idempotency key when you are ready to change the upstream Go service in a follow-up. Until then, `POST /v1/orders` on the payments service is the saga entry point, and the demo's own checkout, Kafka, Jaeger, Prometheus, and OpenSearch keep working beside it.

Set `OPENSEARCH_URL=http://opensearch:9200` if the demo service name matches your checkout of 3.2.0. The logs MCP reads OpenSearch when that variable is set and falls back to the payments log table otherwise.

Jaeger in the demo listens on 16686. Set `JAEGER_URL` to that service if the demo's hostname differs from `jaeger`.
