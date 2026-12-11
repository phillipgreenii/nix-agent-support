# ccpool janitor has not completed a run recently

## What it means

the ccpool handler's janitor has not completed a run, nor finished any role, for more than 30 minutes while the host was awake.

ccpool_janitor_last_success_timestamp_seconds and ccpool_janitor_role_last_success_timestamp_seconds are both more than 3 janitor intervals (30 minutes, interval 10 minutes) old and stayed that way for an hour, while Prometheus's own scrape shows the host awake for at least 30 of the last 60 minutes (a sleeping host does not alert), so closed-bead sessions, orphans and stale locks are no longer swept between dispatches.

## Where to check

- First check the janitor's launchd log (the LaunchAgent's StandardErrorPath), then host load and whether the machine was asleep, then run one pass by hand: pg-router-handler-ccpool janitor with the agent's --config and --role-file arguments.
- A run that only hits its deadline does not count as a success, see pg-router-ccpool-janitor-deadline.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

ccpool_janitor_last_success_timestamp_seconds and ccpool_janitor_role_last_success_timestamp_seconds are both more than 3 janitor intervals (30 minutes, interval 10 minutes) old and stayed that way for an hour, while Prometheus's own scrape shows the host awake for at least 30 of the last 60 minutes (a sleeping host does not alert), so closed-bead sessions, orphans and stale locks are no longer swept between dispatches.
