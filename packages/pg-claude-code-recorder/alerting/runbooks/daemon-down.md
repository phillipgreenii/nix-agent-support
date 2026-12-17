# pg-claude-code-recorder daemon is down

## What it means

Prometheus has had no successful scrape of the recorder (`up{job="pg-claude-code-recorder"}` is 0, or the series is gone) for over 2 minutes, about four scrapes in a row at the 30s interval (`pg-ccrec-daemon-down`, critical). The recorder is not copying; Claude Code files changed meanwhile are caught up on restart (no loss while `remove.enable` is false). The rule is quiet while a pg-router router pause is active and while the host is asleep or in a DarkWake (Prometheus is suspended too, so a gap after wake is not a down daemon).

## The startup window

The daemon opens its metrics listener first thing in a start, before it reads the journal, opens the index and runs the recoveries (together several minutes on the live store, 9 to 17 minutes on the loaded host before this change). A restart is therefore scraped from its first seconds and this alert does not fire for a slow start. During that window the recorder copies nothing and answers no requests, and `startup_elapsed_seconds` is the age of the start (0 once it serves). A start that does not finish serving fires `pg-ccrec-startup-stuck` after 30 minutes instead (see its runbook). If this alert fires, the process is not listening at all: it crashed, was killed, or has not yet reached `Open` (a launchd throttle between restarts).

## Where to check

- `pg-claude-code-recorder status`.
- The recorder log: `launchd-stderr.log` in the launch agent log directory (in Loki: `{service_name="pg-claude-code-recorder"} | json`).
- `launchctl list | rg pg-claude-code-recorder` for the launch agent's last exit status.

## Possible causes

- The daemon crashed or was killed; the launch agent restarts it, so a crash loop shows as repeated starts in the log.
- The daemon refused to start (`schema_rebuild_required`, exit 8; see the schema rebuild runbook).
- The metrics port (default 49320) is taken by another process, or `metrics.port` differs from the scrape target.
- The home-manager generation was deactivated while the darwin module still registers the target.

## Resolution

Run `pg-claude-code-recorder status`, then read the launch agent log for the exit reason. Restart the agent with `launchctl kickstart -k gui/$(id -u)/<label>` once the cause is fixed. The alert resolves on the first successful scrape.
