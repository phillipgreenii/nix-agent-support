# pg-router flox environment is unavailable (flox roles blocked)

## What it means

flox cannot activate the monorepo environment, so every pg-router role that needs flox is held. Not having flox is not an acceptable resting state (operator ruling, Phillip, 2026-12-15: "if flox fails, then that should be a large and loud failure. not having flox isn't a good state to be in."), so this alert is critical and is the only page for the cause: pg-router-failure-rate excludes reason=flox-unavailable.

Two things fire it:

- `pg_router_resource_level` for a `flox_*` resource stayed above 0 for over 5 minutes. The `flox-sensor` probe (`pg-router-sensors flox-sensor`) runs `<flox> -q activate -d <dir> -- /usr/bin/true` under a timeout and answers UNAVAILABLE when it exits non-zero, times out or cannot start. Every role that requires the resource is held, not re-offered on every poll.
- `pg_router_failures_total{reason="flox-unavailable"}` rose in the last 10 minutes: a ccpool session whose pane tail, or a command role whose stderr tail, carries the marker `pg-wrap[flox]` (the wrap entry's flox layer failed).

## Where to check

- `pg-router level list` shows the `flox_*` resource, its level (0 is AVAILABLE) and its age; `pg-router explain <role>` names a blocked role.
- The sensor prints its reason to stderr (exit code, `timeout`, `cannot run <flox>` or the redacted stderr tail); run it by hand with `pg-router-sensors flox-sensor --raw --config <its config>`.
- Run the probe interactively, as the router user, in the directory the resource watches (the `dir` of the sensor config, the global worktree): `flox activate -d <dir>` and read the error. A failing activation is usually a missing or moved `flox` binary, a corrupt or stale `.flox/env` lock, a failed environment build or fetch (network, VPN, a binary cache or auth problem), or a full disk.

## Possible causes

- The flox binary at the configured absolute path is missing or was replaced (an upgrade moved it).
- The environment in `<dir>` cannot build or resolve its packages (the lock is out of date, or the network or VPN is down).
- The probe is only slow: a cold build exceeds the sensor timeout. The timeout is the `timeout` key of the sensor config.

## Resolution

Fix flox in the interactive run above until `flox activate -d <dir> -- /usr/bin/true` exits 0. The sensor then reads AVAILABLE on its next pull, the held roles resume without a restart, and the alert resolves on its own once neither clause holds. Do not force the level with an override: it would start roles that fail at launch.
