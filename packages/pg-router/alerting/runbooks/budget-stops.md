# pg-router session budget stops repeating (by role)

## What it means

pg-router role <role> has hit its session budget 2 or more times in the last hour.

sum by (role) (increase(pg_router_failures_total{class="handler-error",reason="budget-exceeded"}[1h])) >= 2 for role <role> -- sessions are being hard-stopped at their budget repeatedly (a single stop in an hour does not page; it stays visible as pg_router_failures_total{reason="budget-exceeded"}).

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Repeats usually mean the same bead is re-failing, not routine contention: one past case was a leaked session re-absorbed on every redelivery.
- Which limit (tokens/cost/time), pool, used-vs-cap and bead are in the handler error text and the handler's eventlog hard_stop record, not in labels (DEC-OBS-3).

## Resolution

A fresh series after a pg-router restart undercounts by one (increase() does not count the first sample), so the first stop after a restart is not counted.
