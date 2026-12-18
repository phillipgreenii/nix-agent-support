# Hermes cron scheduler heartbeat stale

## What it means

`hermes-cron-heartbeat-stale` (critical): `hermes_cron_scheduler_heartbeat_age_seconds` has been above 300 seconds for over 5 minutes while the gateway is reporting. The ticker thread is stuck or dead, so no scheduled job runs, the wake-gated checks included. The scheduler ticks about once a minute.

## Where to check

- Read `errors.log` and `agent.log` under `HERMES_HOME/logs` for the last scheduler lines.
- `hermes cron list` as the user Hermes runs as shows the jobs and their next run times.
- The rule is in `home/programs/hermes/alerting/rules.yaml`.

## Possible causes

- The ticker thread raised and exited, or is blocked on a hung job.
- The gateway is wedged while still exporting its gauges.

## Not caused by

A sleeping host: the rule is gated on Prometheus's own self-scrape. A dead gateway is `hermes-gateway-down`'s job.

## Resolution

Restart the gateway as the operator with `launchctl kickstart -k gui/$UID/com.phillipg.hermes-gateway` and read `errors.log` for the cause. The alert resolves when the heartbeat age drops below 300 seconds.
