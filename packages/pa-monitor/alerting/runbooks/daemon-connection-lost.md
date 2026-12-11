# pa-monitor lost connection to daemon

## What it means

A pa-monitor component (the cmux-bridge or the TUI) has reported `pa_monitor_daemon_connected` below 1 for more than five minutes, so it cannot reach the daemon (`pa-monitor-daemon-connection-lost`, warning). The alert is held for 15 minutes after the connection returns so a sleep gap or a brief reconnect does not resolve and fire again.

## Where to check

- `pa-monitor status` shows whether the daemon is running.
- `launchctl list` shows the pa-monitor-daemon launch agent and its last exit status.
- The daemon log in the launch agent log directory.

## Possible causes

- The pa-monitor daemon is not running (crashed, stopped or being upgraded).
- The daemon socket is gone or owned by another user.
- A client is older than the daemon and re-launching itself (see the client self-restart notes in the package README).

## Resolution

Start or restart the daemon launch agent, then confirm `pa-monitor status` answers. The component reconnects by itself and the alert clears after the 15 minute hold.
