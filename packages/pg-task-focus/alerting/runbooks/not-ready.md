# pg-task-focus not ready (stuck replay)

## What it means

`pg_task_focus_ready` has been 0 for over 2 minutes (`pg-task-focus-not-ready`, critical). The daemon has not finished replaying `events.jsonl`, or the first store writability check keeps failing, so it serves no requests.

## Where to check

- Read `/readyz` for the failing check.
- Compare `pg_task_focus_replay_duration_seconds` from earlier starts.
- Check free space and permissions of the data directory.

## Possible causes

- The replay is stuck or very slow (a very large log).
- The data directory is full, missing or not writable by the user.

## Not caused by

The daemon being down: a missing series is reported by the daemon-down rule.

## Resolution

Free disk space or fix the permissions the `/readyz` check names, then restart `com.phillipg.pg-task-focus`. The alert resolves once the daemon reports ready and stays resolved for the `keep_firing_for` window.
