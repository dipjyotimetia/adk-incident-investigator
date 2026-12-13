# Outbox relay stall

**Alert:** `OutboxUnpublished`

**Evidence:** `outbox_unpublished` stays above zero, inbound lag does not grow, flag `outboxRelayStall` is on.

**Action:** `restart-service` with `service=outbox-relay`.

The shim clears the stall flag. Unpublished rows are then published on the next relay tick. If Kafka itself is down, restarting the relay will not help; the relay logs the publish error and leaves the row unpublished.
