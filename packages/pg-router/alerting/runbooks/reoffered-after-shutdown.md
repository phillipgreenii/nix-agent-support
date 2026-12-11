# pg-router events re-offered after shutdown (restart loop)

## What it means

pg-router handed back three or more in-flight offers in the last hour because it was shutting down.

pg_router_events_reoffered_after_shutdown_total increased by 3 or more in one hour: dispatches in flight were cut short by a router shutdown and handed back to be re-offered by the next router.

## Where to check

- Check the router's launchd job and its log for why it keeps stopping (a crash, a failing health check, repeated applies), and `pg-router status` for the role named by this alert's role label.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

One or two is an ordinary restart; three in an hour is a restart loop.
