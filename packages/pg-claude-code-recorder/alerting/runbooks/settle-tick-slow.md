# pg-claude-code-recorder settle tick is slow

## What it means

The last settle tick took over 60 seconds for 15 minutes (`pg-ccrec-settle-tick-slow`, warning): the step that settles Conversations is slow.

## Where to check

- The settle tick duration panels of the recorder dashboard.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`). (the settle stage events).

## Possible causes

- A large backlog of Conversations to settle after a restart or a long sleep.
- The index database is slow (a checkpoint, a rebuild, or a full disk).
- Host contention.

## Resolution

Wait for a backlog to drain; if it persists, read the stage timings in the log and run `pg-claude-code-recorder status`. Restart the daemon only if the tick never completes.
