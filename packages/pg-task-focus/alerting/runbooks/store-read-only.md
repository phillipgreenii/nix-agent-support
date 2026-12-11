# pg-task-focus store is read-only

## What it means

`pg_task_focus_store_read_only` is above 0 (`pg-task-focus-store-read-only`, critical). A failed append could not be rolled back, or its fsync failed, so the store refuses every mutation until the process restarts and runs crash recovery. Reads keep working and every client shows READ-ONLY with the reason.

## Where to check

- Read the Error lines in the launchd log under `~/.local/state/pg-task-focus/` for the failed append.
- Check free space and the health of the volume holding the data directory.

## Possible causes

- A write or fsync failure on the events log (a full disk, a failing volume).
- A projection failure after the events were made durable.

## Not caused by

A merely unwritable data directory: that is the store-unwritable rule, which clears without a restart.

## Resolution

Fix the disk cause, then restart `com.phillipg.pg-task-focus` (`launchctl kickstart -k gui/$(id -u)/com.phillipg.pg-task-focus`) so startup recovery runs. A mutation that answered 503 has an unknown outcome, so retry it with the same id. The alert stays firing for the `keep_firing_for` window after the restart.
