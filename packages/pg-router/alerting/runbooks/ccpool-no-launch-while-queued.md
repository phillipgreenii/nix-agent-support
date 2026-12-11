# no ccpool session launched while ccpool work is queued

## What it means

work has waited for a ccpool role for 2 hours and no ccpool session launched.

pg_router_queue_depth stayed above 0 on every scrape of the last 2 hours for a ccpool-backed queue (review.ready, feedback.ready, work.ready, drain.<tracker>, escalated.<tracker>) while ccpool_launch_outcome_total recorded no launch of any kind in that window, and that held for another 15 minutes.

## Where to check

- First check ccpool_pool_capacity (pg-router-ccpool-pool-capacity-absent fires when the recorder is down), then `pg-router status` for the roles' decline backoff and `ccpool --pool <pool> list --json`.

## Possible causes

- A five_hour or spend usage window that stayed at its limit for more than 2 hours looks the same and is not a defect.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
