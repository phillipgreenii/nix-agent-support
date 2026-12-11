# pa-monitor 5h usage limit hit

## What it means

The account's 5 hour (block) usage limit is at the cap: the authoritative used percentage is above 99, or the limit-hit counter increased in the last 5 minutes (`pa-monitor-5h-usage-limit-hit`, warning). The alert is wanted and fires as soon as the limit is hit and clears as soon as the window resets (operator ruling, Phillip, 2026-09-30, verbatim: "it is important that we know as soon as the limit is hit and notify and then clear as soon as it resets."). Its description carries the countdown to the window reset.

## Where to check

- The pa-monitor TUI usage panel shows the block percentage and the reset time.
- The pa-monitor dashboard banner shows the countdown to the reset.
- `pa_monitor_block_usage_percentage` and `pa_monitor_block_usage_resets_at` in Prometheus.

## Possible causes

- Heavy Claude Code use in the current 5 hour window reached the plan cap.
- A session was blocked on a terminal usage-limit while the account percentage read 99 or lower (the limit-hit counter arm).

## Resolution

Nothing to repair: wait for the window to reset, or reduce use until then. The alert clears on the first evaluation after the percentage drops to 99 or lower and no limit hit was recorded in the last 5 minutes.
