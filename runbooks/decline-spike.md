# Authorisation decline spike

**Alert:** `AuthDeclineSpike`

**Evidence:** `payment_auth_declines_total` rising for card brand `visa`, flag `authDeclineSpike` on, DLQ empty, no stuck sagas.

**Action:** `none`

This is a business-rule change, not an infrastructure fault. Restarting payment-auth or replaying the DLQ does not change the decline rule. The postmortem should say so. A later, separate change can toggle the flag off through the normal approval path if the rule was injected by mistake.
