# pg-router escalation-triager failures (by role)

## What it means

pg-router escalation-triage role <role> is failing.

sum by (role) (rate(pg_router_failures_total{class="handler-error",reason="triager-failure"}[10m])) has stayed above 0 for over 30 minutes for role <role> -- the triager role's dispatches are failing.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Bulkheaded out of pg-router-failure-rate; the handler error text and eventlog carry the cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
