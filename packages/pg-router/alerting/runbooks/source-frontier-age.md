# pg-router cursor-feed lane is held behind an unsettled event (by query and lane)

## What it means

The oldest unsettled event of a cursor-feed lane is over 12 hours old, half of the default 24 hour ack_hold_limit.

pg_router_source_frontier_age_seconds, the age of the oldest unsettled event of the lane named by this alert's query and lane labels, stayed above 12 hours (43200 s) for 15 minutes. The source's cursor is held behind that event until a handler accepts it or the hold limit abandons it.

## Where to check

- `pg-router status` and the query's queue, for the event that has not been accepted and the handler that declines it.
- pg_router_source_settle_failures_total for the query, which counts failing settle reports (the cursor cannot advance while they fail).
- pg_router_source_ack_abandoned_total, which counts events the hold limit already abandoned.

## Possible causes

- The handler for the event is declining or down, so the event is never accepted.
- The settle report fails, so an accepted event does not move the cursor.
- The query sets an ack_hold_limit other than the 24 hour default, so the fixed 12 hour bar no longer sits at half of it.

## Resolution

Fix the handler or the settle command so the event is accepted and reported. At the hold limit the core abandons the event visibly (a bounded loss) and the frontier moves on. The alert resolves on its own once the condition stops holding.
