# pg-keep-awake keeper down (seen by pa-monitor)

## What it means

`pa_monitor_keep_awake_keeper_up` has been 0 for over 5 minutes (`pg-keep-awake-keeper-down-pa-monitor`, critical): `pg-keep-awake status --check` reports the keeper not running (exit 5) or cannot be asked. The signal comes from pa-monitor, not from the keeper, so it keeps reporting while the keeper is dead.

## Where to check

- Run `pg-keep-awake status` and `pg-keep-awake status --check`.
- Read the keeper log in `$XDG_STATE_HOME/pg-keep-awake-launchd/`.
- The keeper-side view of the same fault is `pg-keep-awake-keeper-down-leases-live`.

## Possible causes

- The keeper process crashed or was stopped, and launchd has not restarted it yet.
- The keeper's control socket cannot be reached, so the status check fails although the process runs.

## Not caused by

pa-monitor being down: with no series at all the rule stays quiet, and pa-monitor's own liveness and the launchd health rule cover that.

## Resolution

Restart the keeper launchd agent (`launchctl kickstart -k gui/$(id -u)/<keeper label>`), then confirm `pg-keep-awake status --check` exits 0. The alert resolves after the gauge reads 1 and stays resolved for the `keep_firing_for` window.
