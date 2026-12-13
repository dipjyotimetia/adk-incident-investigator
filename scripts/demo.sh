#!/usr/bin/env bash
# Inject one fault, place an order, and wake the investigator.
# Requires the compose stack (or local payments + investigator) and DEMO_INJECT=1.
set -euo pipefail
fault="${1:-poisonMessage}"
payments="${PAYMENTS_URL:-http://127.0.0.1:8090}"
investigator="${INVESTIGATOR_URL:-http://127.0.0.1:8080}"

curl -fsS -X POST "$payments/v1/flags/$fault" -H 'content-type: application/json' -d '{"enabled":true}'
curl -fsS -X POST "$payments/v1/orders" -H 'content-type: application/json' \
  -d "{\"order_id\":\"demo-$fault\",\"amount_cents\":2500,\"card_brand\":\"visa\"}"
curl -fsS -X POST "$payments/v1/relay" -H 'content-type: application/json' -d '{}'
curl -fsS -X POST "$payments/v1/settle" -H 'content-type: application/json' -d '{}'
curl -fsS -X POST "$investigator/webhook/alertmanager?wait=1" -H 'content-type: application/json' -d "{
  \"receiver\": \"investigator\",
  \"status\": \"firing\",
  \"alerts\": [{
    \"status\": \"firing\",
    \"labels\": {\"alertname\": \"SettlementDLQDepth\", \"service\": \"settlement\", \"severity\": \"page\"},
    \"annotations\": {\"summary\": \"$fault injected on the payments slice\"},
    \"fingerprint\": \"demo-$fault\"
  }]
}"
echo
echo "Open $investigator/ui/ and approve or reject. Nothing is written until you do."
