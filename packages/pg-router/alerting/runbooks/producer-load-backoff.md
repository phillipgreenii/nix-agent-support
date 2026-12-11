# pg-router is skipping every producer tick because host load is above its backoff threshold

## What it means

pg-router has skipped most producer ticks for 30m because host load is above its backoff threshold.

pg-router skipped producer ticks (no event source polled) for most of the last 30m because host load1 exceeded PG_ROUTER_LOAD_BACKOFF_THRESHOLD (default 50).

## Where to check

- Reduce host load (check the number of concurrent sessions and builds), or raise the threshold.
- Inspect: grep "producer tick skipped" in the pg-router stderr log.

## Possible causes

- Every source is stale for this one reason; nothing failed.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
