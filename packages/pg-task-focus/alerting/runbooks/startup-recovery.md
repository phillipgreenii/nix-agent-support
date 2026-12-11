# pg-task-focus recovered the end of its log

## What it means

`pg_task_focus_startup_recovery` is above 0 and the daemon started less than an hour ago (`pg-task-focus-startup-recovery`, warning). A crash left an unacknowledged final line or batch, and startup recovery trimmed it.

## Where to check

- Look for the sidecar `events.jsonl.recovered-<UTC stamp>-<n>` beside `events.jsonl` in the data directory.
- Read the launchd log under `~/.local/state/pg-task-focus/` for the crash before the start.

## Possible causes

- The daemon crashed or was killed mid-append.
- The host lost power during a write.

## Not caused by

Data loss: nothing acknowledged was lost; the copied bytes were never committed.

## Resolution

No action is required. Inspect the sidecar if you doubt that nothing acknowledged was lost, and find out why the daemon stopped (the restart-loop runbook if it repeats). The alert clears an hour after the start.
