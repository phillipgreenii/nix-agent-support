# Hermes cron jobs overdue

## What it means

`hermes-cron-jobs-overdue` (warning): `hermes_cron_jobs_overdue` has been above 0 for over 10 minutes while the gateway is reporting. An enabled job is past its next run time plus its grace period, so a scheduled check did not run.

## Where to check

- Run `hermes cron list` as the user Hermes runs as to see which job is overdue.
- Read `errors.log` under `HERMES_HOME/logs` for that job's failures.
- The rule is in `home/programs/hermes/alerting/rules.yaml`.

## Possible causes

- A previous run of the job is still going or hung, so the next one has not started.
- The job failed at launch (a missing script or tool) and was not rescheduled.
- The scheduler itself is stuck, which `hermes-cron-heartbeat-stale` also reports.

## Not caused by

A sleeping host: the rule is gated on Prometheus's own self-scrape, so the gap of a sleep leaves it quiet.

## Resolution

Fix the cause shown for the job, or restart the gateway as the operator with `launchctl kickstart -k gui/$UID/com.phillipg.hermes-gateway`. The alert resolves when no job is overdue.
