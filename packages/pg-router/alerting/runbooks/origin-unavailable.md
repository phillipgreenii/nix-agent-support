# pg-router dispatch origin is unavailable (dispatches declined)

## What it means

pg-router is declining dispatches because a watched git origin is unavailable.

rate(pg_router_failures_total{reason="origin-unavailable"}[10m]) has stayed above 0 for over 15 minutes.

## Where to check

- Find the origin and its class with `pg-router-handler-ccpool origin status` or the handler logs, then apply the matching remediation. mount-missing: check that the checkout volume is mounted. auth-unavailable: renew the step cert in an interactive shell. network: check network/VPN connectivity to the git host. timeout: if the handler log shows the step-CA prompt "browser has been opened to visit ... auth", renew the step cert in an interactive shell (same as auth-unavailable); otherwise check network and git host health, then retry. unknown: inspect the handler log for the origin.

## Possible causes

- To stop gating an origin deliberately, use `pg-router-handler-ccpool origin ignore`.
- Runbook: docs/runbooks/dispatched-session-git-origin-auth.md.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
