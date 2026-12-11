# pa-monitor session metrics are stale

## What it means

The last successful corpus scan of pa-monitor is more than 15 minutes old (or none has succeeded since the daemon started), so the session gauges are the last good values or absent, not current (`pa-monitor-scan-stale`, warning). The rule is quiet while Prometheus is not scraping itself densely, because a sleeping host makes every stamp look old.

## Where to check

- `pa-monitor status` and the pa-monitor daemon log for scan errors or deadlines.
- `pg-claude-code-recorder status`: the scan reads the recorder.
- `pa_monitor_scan_last_success_timestamp` in Prometheus shows when the last scan succeeded.

## Possible causes

- The recorder is not answering or its query times out.
- The pa-monitor daemon is wedged but still serving metrics.
- The daemon never completed a scan since it started (the stamp is 0).

## Resolution

Fix the recorder first when it is down or slow, then restart the pa-monitor daemon if the stamp does not advance. The alert resolves once a scan succeeds and the stamp is under 15 minutes old.
