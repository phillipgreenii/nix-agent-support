# pg-task-focus replay is slow

## What it means

`pg_task_focus_replay_duration_seconds` is above 5 (`pg-task-focus-slow-replay`, info). The last startup replay of `events.jsonl` took more than 5 seconds. This is a sizing flag, not a fault.

## Where to check

- Compare `pg_task_focus_replay_duration_seconds` over time in the pg-task-focus dashboard.
- Check the size of `events.jsonl` in the data directory.

## Possible causes

- The log has grown: every start replays it whole and every mutation validates by replaying it.
- The host was under heavy load at the start.

## Not caused by

A stuck replay: that is the not-ready rule.

## Resolution

No action is needed for a single slow start. If it stays high, a snapshot (not designed yet) is worth a bead. The alert resolves on the next start with a faster replay.
