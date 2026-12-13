#!/usr/bin/env bash
# One mock-model scenario per agent against a running slim stack.
set -euo pipefail
pay="${PAYMENTS_URL:-http://127.0.0.1:8090}"
inv="${INVESTIGATOR_URL:-http://127.0.0.1:8080}"
fraud="${FRAUD_URL:-http://127.0.0.1:8081}"
dispute="${DISPUTE_URL:-http://127.0.0.1:8082}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

approve() {
  local base="$1" file="$2" expect="$3"
  python3 - "$base" "$file" "$expect" <<'PY'
import json, sys, urllib.request
base, path, expect = sys.argv[1:]
body = json.load(open(path))
assert body.get("status") in ("awaiting_approval", "executed", "complete"), body.get("status")
if body.get("status") == "awaiting_approval":
    req = urllib.request.Request(
        base + "/api/investigations/" + body["session_id"] + "/decision",
        data=json.dumps({"approved": True, "approver": "ci"}).encode(),
        headers={"content-type": "application/json"},
    )
    out = urllib.request.urlopen(req).read().decode()
    print(out[:800])
    assert expect in out, out[:800]
else:
    print(body.get("status"))
PY
}

echo "== incident: poison message =="
curl -fsS -X POST "$pay/v1/flags/poisonMessage" -H 'content-type: application/json' -d '{"enabled":true}'
echo
curl -fsS -X POST "$pay/v1/orders" -H 'content-type: application/json' \
  -d '{"order_id":"ci-poison","amount_cents":2500,"card_brand":"visa"}'
echo
curl -fsS -X POST "$pay/v1/relay" -H 'content-type: application/json' -d '{}' >/dev/null
curl -fsS -X POST "$pay/v1/settle" -H 'content-type: application/json' -d '{}' >/dev/null
curl -fsS -X POST "$inv/webhook/alertmanager?wait=1" -H 'content-type: application/json' \
  -o "$tmp/inv.json" \
  -d '{"receiver":"investigator","status":"firing","alerts":[{"status":"firing","labels":{"alertname":"SettlementDLQDepth","service":"settlement","severity":"page"},"annotations":{"summary":"poisonMessage injected"},"fingerprint":"ci-poison"}]}'
python3 -c 'import json,sys; b=json.load(open(sys.argv[1])); p=b.get("proposal") or {}; print(b.get("status"), p.get("fault"), p.get("action")); assert b.get("status")=="awaiting_approval" and p.get("fault")=="poisonMessage" and p.get("action")=="replay-dlq", p' "$tmp/inv.json"
approve "$inv" "$tmp/inv.json" "executed"

echo "== fraud: visa_new_device =="
curl -fsS -X POST "$fraud/api/cases?wait=1" -H 'content-type: application/json' \
  -o "$tmp/fraud.json" \
  -d '{"pattern":"visa_new_device","id":"visa_new_device"}'
python3 -c 'import json,sys; b=json.load(open(sys.argv[1])); print(b.get("status"), b.get("session_id"))' "$tmp/fraud.json"
approve "$fraud" "$tmp/fraud.json" "execute"

echo "== dispute: large fraud needs a person =="
curl -fsS -X POST "$dispute/api/cases?wait=1" -H 'content-type: application/json' \
  -o "$tmp/disp.json" \
  -d '{"id":"dsp-fraud-large"}'
python3 -c 'import json,sys; b=json.load(open(sys.argv[1])); print(b.get("status"), b.get("session_id"))' "$tmp/disp.json"
approve "$dispute" "$tmp/disp.json" "execute"
echo "mock flows ok"
