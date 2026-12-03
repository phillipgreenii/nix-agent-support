# pg-claude-code-recorder write-ahead log is large

## What it means

The index database write-ahead log is over 1 GiB for 15 minutes (`pg-ccrec-wal-large`, warning); the periodic TRUNCATE checkpoint should keep it near its baseline.

## Where to check

- `pg-claude-code-recorder status` for the WAL size and the last checkpoint.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`). (the checkpoint events).

## Possible causes

- A long reader holds the WAL open so the checkpoint cannot truncate it.
- Checkpoints are failing (a full disk, see the blocked-no-space runbook).
- A rebuild is writing heavily.

## Resolution

Find and end the long reader (a stuck query or tool), or restart the daemon so the next checkpoint truncates the log. Free space first if checkpoints are blocked.
