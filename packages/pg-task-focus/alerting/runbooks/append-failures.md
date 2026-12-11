# pg-task-focus appends failing

## What it means

`pg_task_focus_append_failures_total` increased in the last 10 minutes (`pg-task-focus-append-failures`, critical). Stage `write` means the write failed, `fsync` that the sync failed, `project` that the events are durable but the new state could not be adopted.

## Where to check

- Read the Error log lines in the launchd log under `~/.local/state/pg-task-focus/` for the cause.
- Check the `stage` label of the counter in the pg-task-focus dashboard.
- Check free space on the data volume.

## Possible causes

- A full or failing disk.
- A bug in projecting a stored event.

## Not caused by

The daemon being down: a missing series is reported by the daemon-down rule.

## Resolution

A write failure that rolled back leaves the store writable; the other stages make it read-only (see the store-read-only runbook), which needs a daemon restart. Fix the cause the log names. The alert resolves once no append has failed for 10 minutes.
