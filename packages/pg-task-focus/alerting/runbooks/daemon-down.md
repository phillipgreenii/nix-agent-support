# pg-task-focus daemon down

## What it means

`up{job="pg-task-focus"}` has been 0, or has gone missing while Prometheus was scraping itself, for over 5 minutes (`pg-task-focus-daemon-down`, critical). The daemon is not running, refuses to start, or its listener is not on the scraped port. No tasks or cycles can be read or changed until it is back.

## Where to check

- Read the last Error line of the launchd log under `~/.local/state/pg-task-focus/`.
- Run `pg-task-focus check` and `pg-task-focus config check`.
- Check `launchctl print gui/$(id -u)/com.phillipg.pg-task-focus` for the job state.

## Possible causes

- A daemon that refuses to start: a corrupt log, an unknown event version, a second daemon holding the lock, a bad configuration, or an active profile the configuration no longer defines.
- The process crashed (the restart-loop rule covers a daemon that runs and then crashes).
- The listener is not on the scraped port.

## Not caused by

The host sleeping: the rule is gated on Prometheus scraping itself, so a sleep cannot fire it.

## Resolution

Fix the cause the log names, then restart `com.phillipg.pg-task-focus` (`launchctl kickstart -k gui/$(id -u)/com.phillipg.pg-task-focus`). The alert resolves when the next scrape succeeds.
