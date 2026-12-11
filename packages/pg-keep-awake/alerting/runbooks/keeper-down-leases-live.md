# pg-keep-awake keeper down while leases were live

## What it means

`pg_keep_awake_leases_live` was above 0 within the last 30 minutes and `pg_keep_awake_keeper_up` is no longer reporting 1 for 5 minutes (`pg-keep-awake-keeper-down-leases-live`, critical). A dead keeper emits nothing, so the rule reads the last known lease count; OTel push staleness makes detection take about 5 minutes. Requests still succeed while the keeper is down, but nothing applies the battery rule or holds the assertion.

## Where to check

- Run `pg-keep-awake status` and `pg-keep-awake status --check`.
- Read the keeper log in `$XDG_STATE_HOME/pg-keep-awake-launchd/` (launchd stdout and stderr) and in Loki through the keeper's OTel logs.
- The pa-monitor view of the same fault is `pg-keep-awake-keeper-down-pa-monitor`.

## Possible causes

- The keeper process crashed or was killed, and launchd has not restarted it yet or is throttling restarts.
- The keeper is wedged but alive, so it stopped pushing metrics.
- The OTel push path is broken, so the keeper runs but its series stopped arriving.

## Not caused by

The host sleeping: the rule is gated on Prometheus scraping itself, so a sleeping or dark-waking host stays quiet and a dead keeper alerts about 4 minutes after the wake.

## Resolution

Restart the keeper launchd agent (`launchctl kickstart -k gui/$(id -u)/<keeper label>`), then confirm `pg-keep-awake status` reports the keeper running. The alert resolves once `pg_keep_awake_keeper_up` reports 1 again, or when the last known leases age out of the 30 minute window.
