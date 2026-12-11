# pg-gwm collector has not published

## What it means

The exporter's background collector has not published a fresh snapshot for over 10 minutes (`time()` minus `pg_gwm_collector_last_success_timestamp_seconds` above 600 seconds while the host is awake; `pg-gwm-collector-stale`, warning). Every `pg_gwm_` gauge served is a frozen snapshot, the reaper ages included.

## Where to check

- The launchd log under `~/.local/state/pg-gwm-exporter/`.
- `pg_gwm_collector_collect_errors_total` and `pg_gwm_collector_collect_duration_seconds` show how the passes end.

## Possible causes

- The collection loop is wedged.
- Every pass fails or times out.

## Not caused by

A sleeping host or a dark wake: the rule is gated on Prometheus's own self-scrape being dense. An exporter that is down altogether fires `pg-gwm-exporter-down` instead.

## Resolution

Restart the agent `com.phillipg.pg-gwm-exporter` and read the log for the reason the loop stopped.
