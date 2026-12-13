#!/usr/bin/env bash
# Seed a realistic incident scenario (or a raw fault flag), place an order,
# and wake the investigator. Requires DEMO_INJECT=1 on payments.
set -euo pipefail
name="${1:-pool-exhaustion}"
payments="${PAYMENTS_URL:-http://127.0.0.1:8090}"
investigator="${INVESTIGATOR_URL:-http://127.0.0.1:8080}"

alertname="SettlementDLQDepth"
service="settlement"
summary="$name injected on the payments slice"
fingerprint="demo-$name"

# Prefer named scenarios (rich multi-service telemetry + red herrings).
if python3 - "$payments" "$name" <<'PY'
import json, sys, urllib.request
base, name = sys.argv[1], sys.argv[2]
with urllib.request.urlopen(base + "/v1/scenarios") as r:
    doc = json.load(r)
ids = {s.get("id") for s in doc.get("scenarios", [])}
sys.exit(0 if name in ids else 1)
PY
then
  echo "Seeding scenario: $name"
  resp="$(curl -fsS -X POST "$payments/v1/scenarios/$name" -H 'content-type: application/json' -d '{}')"
  echo "$resp"
  alertname="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["alert"]["alertname"])' <<<"$resp")"
  service="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["alert"]["service"])' <<<"$resp")"
  summary="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["alert"]["summary"])' <<<"$resp")"
  fault="$(python3 -c 'import json,sys; print(json.load(sys.stdin)["fault"])' <<<"$resp")"
  fingerprint="demo-$name"
else
  echo "Toggling raw fault flag: $name"
  fault="$name"
  curl -fsS -X POST "$payments/v1/flags/$name" -H 'content-type: application/json' -d '{"enabled":true}' >/dev/null
fi

curl -fsS -X POST "$payments/v1/orders" -H 'content-type: application/json' \
  -d "{\"order_id\":\"demo-$name\",\"amount_cents\":2500,\"card_brand\":\"visa\"}" >/dev/null
curl -fsS -X POST "$payments/v1/relay" -H 'content-type: application/json' -d '{}' >/dev/null
curl -fsS -X POST "$payments/v1/settle" -H 'content-type: application/json' -d '{}' >/dev/null

curl -fsS -X POST "$investigator/webhook/alertmanager?wait=1" -H 'content-type: application/json' -d "{
  \"receiver\": \"investigator\",
  \"status\": \"firing\",
  \"alerts\": [{
    \"status\": \"firing\",
    \"labels\": {\"alertname\": \"$alertname\", \"service\": \"$service\", \"severity\": \"page\", \"scenario\": \"$name\", \"fault\": \"$fault\"},
    \"annotations\": {\"summary\": \"$summary\"},
    \"fingerprint\": \"$fingerprint\"
  }]
}"
echo
echo "Open $investigator/ui/ and approve or reject. Nothing is written until you do."
echo "Scenario/fault: $name (catalogue fault: $fault)"
