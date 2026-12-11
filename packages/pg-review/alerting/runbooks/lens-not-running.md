# pg-review lens not running on its schedule

## What it means

For the lens, scope and schedule on the alert, `time()` minus the end of the schedule's latest Filed window is more than twice that window's length, for 30 minutes (`pg-review-lens-not-running`, warning). The lens has stopped filing on its schedule. A schedule that never filed has no such series, so the unfiled-window alert covers it.

## Where to check

- Run `pg-review job status` and `pg-review job show-run <id>` for the latest runs and their outcomes.
- Check the router and the maintain heartbeat that start scheduled runs.

## Possible causes

- The router or the maintain heartbeat stopped starting the schedule.
- Every recent run of the schedule was Skipped or Failed, so no window was Filed.

## Not caused by

A sleeping host: the rule is gated on Prometheus scraping itself, so a sleep stays quiet and a dead schedule alerts after the gate reopens.

## Resolution

Fix the cause the job status shows, then run the lens by hand with `pg-review job run`. A manual run does not clear this alert: it resolves when the schedule files its next window.
