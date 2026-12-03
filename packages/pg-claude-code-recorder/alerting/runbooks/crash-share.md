# pg-claude-code-recorder crashed share of Conversation ends is high

## What it means

Crashed or suspected-crashed Conversations are over 20 percent of the Conversation ends in a day (with at least 20 ends): Claude Code processes are dying without a clean exit (`pg-ccrec-crash-share`, warning).

## Where to check

- `pg-claude-code-recorder status` and the crash-share panel of the recorder dashboard.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).

## Possible causes

- A Claude Code release that crashes on exit.
- The host rebooted or lost power with sessions open.
- The registry went stale at discovery for many Processes (see the registry evidence in the log).

## Resolution

Identify the crashed Conversations from the end events, check the Claude Code version and host stability, and report a crashing release upstream. The share falls as the day window moves on.
