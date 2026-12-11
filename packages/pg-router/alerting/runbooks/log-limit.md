# pg-router event log is at its size limit (emitters halted or events rejected)

## What it means

pg-router event log is near or at its size limit: polled emitters halted and/or events being rejected.

pg_router_emitters_halted has been 1, or pg_router_enqueue_rejected_total has been increasing, for over 10 minutes: queue.jsonl is past 90% of max_log_bytes (polled emitters halted; listeners, timers and pushed events still run), at the limit (new events rejected with log_full), or unwritable (rejected with log_unwritable).

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- `pg-router status` shows the state (queue log line) and the TUI shows it in the header and a notice.

## Resolution

Remedy: wait for queued events to expire (the log compacts automatically); run `pg-router log compact` (or restart pg-router) to compact now - `pg-router log compact --dry-run` previews it; raise PG_ROUTER_MAX_LOG_BYTES (or [pool].max_log_bytes) and restart; or stop the daemon and move queue.jsonl aside (this LOSES the queued events). log_unwritable: free disk space / fix permissions on the log directory (the daemon resumes by itself).
