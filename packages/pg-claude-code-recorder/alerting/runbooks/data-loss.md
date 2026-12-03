# pg-claude-code-recorder dropped bytes

## What it means

`dropped_bytes_total` increased in the last hour for the reason shown: the recorder dropped bytes it could not keep (`pg-ccrec-data-loss`, warning). This is the loss signal; every reason is an event worth reading.

## Where to check

- The `reason` label of the alert names the cause.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- The source file was truncated or rotated by Claude Code before the recorder copied it.
- A copy gave up after repeated errors.

## Resolution

Read the drop events in the log for the file and byte range, check whether Claude Code still holds the data, and run `pg-claude-code-recorder doctor`. The alert clears an hour after the last drop.
