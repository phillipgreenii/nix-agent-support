# pa-monitor weekly usage limit hit

## What it means

The account's weekly (7 day) usage limit is at the cap: the authoritative used percentage is above 99, or the limit-hit counter increased in the last 5 minutes (`pa-monitor-weekly-usage-limit-hit`, warning). The alert is held for 5 minutes after the condition clears; against a 7 day window a late clear is immaterial and the hold damps flapping. Its description carries the countdown to the window reset.

## Where to check

- The pa-monitor TUI usage panel shows the weekly percentage and the reset time.
- The pa-monitor dashboard banner shows the countdown to the reset.
- `pa_monitor_week_usage_percentage` and `pa_monitor_week_usage_resets_at` in Prometheus.

## Possible causes

- Heavy Claude Code use during the week reached the plan cap.
- A session was blocked on a terminal usage-limit while the account percentage read 99 or lower (the limit-hit counter arm).

## Resolution

Nothing to repair: wait for the window to reset, or reduce use until then. The alert clears after the percentage drops to 99 or lower, no limit hit was recorded in the last 5 minutes, and the 5 minute hold passes.
