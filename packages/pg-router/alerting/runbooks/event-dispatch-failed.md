# pg-router a decider dispatch for an issue.changed event ended failed (by role)

## What it means

pg-router role <role> had an issue.changed dispatch end failed in the last hour.

sum by (type, role) (increase(pg_router_dispatch_failed_total{type="issue.changed"}[1h])) >= 1 for type <type> role <role> -- a decider run for an issue ended failed after the router's retry window (the role's max_dispatch_retries and the event's expiry), and the router does not run it again until that issue changes.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- This rule cannot tell whether the issue changed since the failure: the counter carries no per-entity label, so it approximates "a failed decider run with no later change" by "a failed decider run in the last hour".
- The handler error text and the eventlog name the issue.
- Every failed attempt, retried or not, still counts in pg_router_failures_total.

## Resolution

The first failure of a role after a pg-router restart is not counted (increase() takes a new series' first sample as its baseline).
