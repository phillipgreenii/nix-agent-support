# pg-router upstream calls are being killed in a sustained burst (by role)

## What it means

pg-router role <role> has had 10 or more upstream calls killed in 30 minutes.

sum by (role) (increase(pg_router_failures_total{class="handler-error",reason="upstream-killed"}[30m])) >= 10 for role <role> -- handler errors carrying both "scriptout:" and "signal: killed" (pg-connector's 30s scriptout exec timeout killing a slow upstream call, typically gh) are piling up, which the router's bounded re-run and the next change event for the entity will not heal: GitHub is persistently slow or down.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Isolated kills do not page; they are excluded from pg-router-failure-rate and stay visible as pg_router_failures_total{reason="upstream-killed"}.

## Resolution

A fresh series after a pg-router restart undercounts by one (increase() does not count the first sample).
