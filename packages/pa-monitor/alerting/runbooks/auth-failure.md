# pa-monitor authentication failure

## What it means

One or more Claude Code sessions have a terminal authentication failure (HTTP 401): `pa_monitor_sessions_errored{kind="authentication_failed", is_terminal="true"}` is above zero (`pa-monitor-auth-failure`, critical). The rule fires immediately because the error is already terminal; the session cannot continue until the account is logged in again.

## Where to check

- The pa-monitor TUI lists the errored sessions and their error kind.
- `pa-monitor status` shows whether the daemon is scanning.
- The failing session's own pane shows the 401 message.

## Possible causes

- The Claude Code login expired or was revoked.
- The account was switched or logged out on another machine.
- The credentials file or keychain entry was removed.

## Resolution

Run `/login` in an affected Claude Code session to authenticate again. The alert resolves once no session reports a terminal authentication failure.
