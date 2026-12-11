# pg-keep-awake assertion held on battery at or below the release level

## What it means

The keeper holds the sleep assertion, the Mac is on battery and the battery percent is at or below `pg_keep_awake_battery_release_pct`, for over 5 minutes (`pg-keep-awake-held-on-low-battery`, critical). The low-battery rule should have released the assertion, so the Mac may be kept awake until the battery runs out.

## Where to check

- Run `pg-keep-awake status` for the lease, gate and battery state.
- Run `pg-keep-awake config check` to see the configured hold and release percents.

## Possible causes

- The keeper is stuck and no longer applies the battery rule.
- The configured release percent is above what the battery reports, or the battery series is stale.

## Not caused by

The keeper being down: a missing series is reported by the keeper-down rules.

## Resolution

If the keeper is stuck, restart the keeper launchd agent (`launchctl kickstart -k gui/$(id -u)/<keeper label>`); otherwise fix the configuration `pg-keep-awake config check` flags. The alert resolves once the assertion is released, the Mac is on AC power, or the percent rises above the release level, and stays resolved for the `keep_firing_for` window.
