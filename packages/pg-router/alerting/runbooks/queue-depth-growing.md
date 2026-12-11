# pg-router queue depth is growing (by type)

## What it means

pg-router queue depth for type <type> has been growing.

delta(pg_router_queue_depth[30m]) has stayed positive for over 15 minutes for type <type> while the type stayed non-empty on every scrape of the window (it never drained to zero), and the role bound to the type had at least 10 events pending (owed and offerable) on every scrape of the last 30 minutes (a depth that grows only through settled, retained events is not a backlog) -- this event type is being retained faster than it is dispatched and the consumer is falling behind.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- This is the exact per-type buildup observed live in a past incident.
- Boundary with pg-router-queue-slow-growth (the two are complementary, by operator ruling): this rule compares the rise with the backlog (a rise of more than a quarter of the 30 minute average depth), so it catches growth from a small or empty queue and does not fire on a large standing backlog (about 200 or more events at 113 events an hour); pg-router-queue-slow-growth has no ratio against the backlog and is the rule that catches growth on a large standing backlog.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
