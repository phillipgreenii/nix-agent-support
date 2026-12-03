# pg-claude-code-recorder parsing is stuck

## What it means

`parse_lag_bytes` has not reached zero in 15 minutes: the parser is not draining what the copier wrote (`pg-ccrec-parse-stuck`, warning).

## Where to check

- `pg-claude-code-recorder status` for the parse lag and the parser loop.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A line the parser cannot get past (a malformed or oversized record).
- The index database is locked or slow (a long checkpoint or rebuild).
- The parser loop is stalled (see the loop-stalled runbook).

## Resolution

Read the log for parser errors naming the file and offset. A poisoned line is skipped after the documented retries; if the lag persists, restart the daemon and run `pg-claude-code-recorder doctor`.
