# pg-claude-code-recorder copy lag is high

## What it means

`copy_lag_seconds`, the age of the oldest byte the recorder has seen but not yet copied, has been above 120 seconds for 10 minutes: copying is behind (`pg-ccrec-copy-lag`, warning).

## Where to check

- `pg-claude-code-recorder coverage` shows which files lag.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A burst of Claude Code activity larger than the copier keeps up with.
- Copy errors, or a state directory low on space (see the blocked-no-space runbook).
- The host was busy (CPU or disk contention) so the copier starved.

## Resolution

Run `pg-claude-code-recorder coverage`, read the log for copy errors, and free space in the state directory when it is low. The alert resolves once the lag stays under 120 seconds.
