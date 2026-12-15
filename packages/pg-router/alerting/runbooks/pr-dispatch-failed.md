# pg-router pr.changed dispatches ended failed repeatedly (by role)

## What it means

pg-router role <role> had 3 or more pr.changed dispatches end failed in the last hour.

sum by (type, role) (increase(pg_router_dispatch_failed_total{type="pr.changed"}[1h])) >= 3 for type <type> role <role> -- pr.changed dispatches ended failed after the role's retries were exhausted (or the event expired), so those PRs wait for their next change.

## Where to check

- Check the pg-decider work-item lookup backend (beads dolt health) and host load.

## Possible causes

- The handler error text and the eventlog name the PR.

## Resolution

The first failure of a role after a pg-router restart is not counted (increase() takes a new series' first sample as its baseline). A refused work-item lookup is not counted here, it ends as its own outcome in pg_router_dispatch_refused_total{type,role} and is not a failed dispatch.
