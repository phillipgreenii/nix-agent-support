# pg-claude-code-recorder could not do its job for lack of space

## What it means

`blocked_no_space_total` increased in the last 30 minutes for the `op` shown (copy, parse_index, archive, removal_barrier, index_checkpoint or rebuild): the recorder tried that operation and the volume had no room (`pg-ccrec-blocked-no-space`, warning). This is the recorder's disk-space symptom. It names the host cause `host-disk-low` in `inhibited_by`, so it is suppressed while the host disk alert is firing.

## Where to check

- The `op` label names the operation; the `blocked_no_space` events in the log carry the needed and available bytes: `{service_name="pg-claude-code-recorder"} | json | event="blocked_no_space"`.
- `df -h` on the volume holding the state directory; `pg-claude-code-recorder status`.

## Possible causes

- host-disk-low: the host disk is nearly full (the hostmetrics alert `host-disk-low`), so every write fails.
- The recorder state directory grew past what the volume can hold (archive, write-ahead log, index).
- A rebuild needs room for a second copy of `index.db`.

## Resolution

Free space in the state directory (or on the host, when `host-disk-low` is firing), then let the operation retry; it runs again on the next loop. A rebuild needs about the size of `index.db` free.
