# pg-task-focus restart loop

## What it means

`changes(pg_task_focus_start_timestamp_seconds[30m])` is 3 or more (`pg-task-focus-restart-loop`, critical): the daemon restarted at least three times in 30 minutes. It runs and then crashes.

## Where to check

- Read the Error and panic lines in the launchd log under `~/.local/state/pg-task-focus/` just before each restart.
- Run `pg-task-focus check` for the state of the log.

## Possible causes

- A panic on a specific request or event.
- The process being killed (out of memory, a manual kill loop).

## Not caused by

A daemon that refuses to start: it never serves `/metrics`, so the daemon-down rule reports it instead.

## Resolution

Fix the cause the crash lines name, then restart `com.phillipg.pg-task-focus` once. The alert resolves when the restarts fall out of the 30 minute window.
