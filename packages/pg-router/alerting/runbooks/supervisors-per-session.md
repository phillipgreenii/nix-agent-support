# pg-router session with more than one supervisor (by role and session)

## What it means

a ccpool session has been reported with more than one supervisor.

pg_router_supervisors_per_session is above 1 for the role and session named by this alert's labels: the latest dispatch that ended for that session had taken over its lease while an earlier supervisor may still have been alive.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Look at the session with ccpool list and the dispatch rows for the session in the router's events.jsonl; the value drops back to 1 only when a later dispatch for that session reports it.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
