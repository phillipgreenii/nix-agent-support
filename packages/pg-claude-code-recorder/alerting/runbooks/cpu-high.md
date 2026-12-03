# pg-claude-code-recorder CPU use is high

## What it means

The recorder process used more than 1 CPU core, averaged over 10 minutes, for 30 minutes (`pg-ccrec-cpu-high`, warning).

## Where to check

- `pg-claude-code-recorder status` for the active stage.
- The process CPU panel of the recorder dashboard, and a pprof CPU profile through `pprof.sock`.

## Possible causes

- A rebuild or a large settle pass (expected for a while after a schema change).
- A parse or copy loop spinning on a bad file.
- A burst of activity from many concurrent Claude Code sessions.

## Resolution

Take a CPU profile to see the hot loop. A rebuild ends on its own; a spinning loop needs the daemon restarted and the file it spins on identified in the log.
