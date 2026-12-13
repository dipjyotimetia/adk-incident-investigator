# Inventory cache stampede

**Owner:** catalog-team (`#catalog`)  
**Fault:** `cacheStampede`  
**Flag:** `inventoryCacheTTLAggressive`

**Evidence:** inventory logs show `cache_miss_storm` and Postgres queue wait; Redis hit ratio collapses; checkout p99 dominated by `inventory.reserve`. The TTL flag flipped minutes before the burn.

**Red herrings:** concurrent api-gateway TLS deploys, settlement lag from checkout retries, notifications errors from missing confirm events.

**Action**

```json
{"name":"inventoryCacheTTLAggressive","enabled":false}
```

Allow-listed as `toggle-flag`. That also clears the `cacheStampede` fault flag in this demo.
