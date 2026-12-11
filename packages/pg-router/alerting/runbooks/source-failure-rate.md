# pg-router event source failure ratio is high (by source)

## What it means

pg-router source <source> has been failing to produce events.

More than half of source <source>'s query attempts failed over the last hour (at least 3 failures), sustained for 15 minutes -- a query's own command is failing, which is invisible to pg_router_failures_total (dispatch-side only).

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Ratio = increase(pg_router_source_failures_total[1h]) / increase(pg_router_source_duration_seconds_count[1h]).

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
