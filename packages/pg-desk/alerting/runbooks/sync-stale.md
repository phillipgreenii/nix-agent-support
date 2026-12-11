# pg-desk-serve dashboard snapshot is stale

## What it means

`pg_desk_dashboard_stale` has reported 1 for over 10 minutes (`pg-desk-sync-stale`, warning): the served snapshot has not been refreshed within its `staleAfterSeconds` bound. This is pipeline liveness (the desk-heartbeat role stopped advancing `meta.last_heartbeat`), not data age. It is suppressed while a pg-router router pause is active and while a producer load backoff was set in the last 10 minutes, so if it fires neither was in force.

## Where to check

- `pg_desk_dashboard_age_seconds` gives the actual age of the snapshot.
- `pg-desk status` shows the heartbeat line.
- The pg-router `router` resource level (`pg_router_resource_level{resource="router"}`) and the router's own alerts show whether dispatch is healthy.

## Possible causes

- The desk-heartbeat role is not being dispatched (a router fault the pause and backoff guards do not cover).
- The producer tick fails, so the heartbeat query never runs.
- The store cannot be written (a locked or full state directory).

## Resolution

Fix the router or producer fault the router alerts name, or the store problem the serve log shows. The alert resolves once the heartbeat advances and the flag reads 0.
