# pg-task-focus alert sound or notification failing

## What it means

`pg_task_focus_alert_failures_total` increased in the last hour (`pg-task-focus-sound-failing`, warning): the daemon could not post its overtime banner to the notifier daemon. It never affects the cycle itself.

## Where to check

- Check that `pg-osx-notifier` is running and answering on its socket.
- Check System Settings, Notifications, pg-osx-notifier.
- Read the Error lines in the launchd log under `~/.local/state/pg-task-focus/`.

## Possible causes

- The notifier daemon is not running or its socket is gone.
- Notifications are not allowed for the notifier.

## Not caused by

The cycle or store failing: this rule reads only the banner post counter.

## Resolution

Restart `pg-osx-notifier` and allow its notifications. The alert resolves one hour after the last failed post.
