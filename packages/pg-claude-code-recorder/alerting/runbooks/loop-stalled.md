# pg-claude-code-recorder a loop is stalled

## What it means

A daemon loop has not finished a pass within its bound, or a loop pass has been in flight for over 600 seconds, while the daemon is scraped (`pg-ccrec-loop-stalled`, warning); the `loop` label names it. The bounds are 2700 s for `watcher_sweep`, 120 s for `tracker_tick` and `tracker_poll`, 60 s for `status_refresh`.

## Where to check

- `pg-claude-code-recorder status` shows each loop's age.
- A pprof goroutine dump through `pprof.sock` in the state directory.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A deadlock or a call that never returns (a locked database, a hung filesystem call).
- The host was suspended mid-pass (the loop resumes after wake).
- The bounds in the rule no longer match the code bounds (a Go test pins them).

## Resolution

Take the goroutine dump, then restart the daemon. Report a repeated stall of the same loop with the dump.
