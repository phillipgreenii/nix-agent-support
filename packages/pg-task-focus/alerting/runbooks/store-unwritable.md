# pg-task-focus store not writable

## What it means

The writability probe (create and remove a temp file, open `events.jsonl` for append) has failed for over 2 minutes (`pg-task-focus-store-unwritable`, critical). Mutations fail until it clears.

## Where to check

- Check free space on the volume holding the data directory (`df -h`).
- Check that the data directory exists and is owned by the user.
- Read the Error lines in the launchd log under `~/.local/state/pg-task-focus/`.

## Possible causes

- The disk is full.
- The data directory was removed, moved, or its permissions changed.

## Not caused by

The daemon being down: a missing series is reported by the daemon-down rule.

## Resolution

Free space or restore the directory and its ownership. The probe runs on a timer, so the alert resolves on its own and stays resolved for the `keep_firing_for` window. If the store also entered read-only mode, restart the daemon (see the store-read-only runbook).
