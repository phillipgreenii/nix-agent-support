# The scheduled reclaim interval is a cadence, and the scratch-root sweep is time-boxed per run

**Status**: Accepted (decided by the implementing agent on measured evidence; the operator MAY overrule)
**Date**: 2026-12-10
**Deciders**: Phillip Green II (to confirm)

## Context

The scheduled `pg-disk-reclaimer auto` run fires every 900 s (launchd `StartInterval`). Its
JSONL log (`~/.local/state/pg-disk-reclaimer/auto.jsonl`) shows, for the 168 runs from
2026-12-04T09:00Z (after the claude-code-tmp time-box fix) to 2026-12-10:

- 90 runs (54%) took longer than 900 s; median 1128 s, 90th percentile 3862 s, worst 14064 s.
- Free space is always below the level-2 threshold, so every run executes the whole level-2 item
  set rather than skipping.
- Summed item time per item: claude-code-tmp mean 709 s (143 of 168 runs over 300 s, yet 112
  runs freed nothing); nix-store-gc mean 425 s (8 failures at the 1800 s item limit);
  zr-merged-worktrees mean 144 s; library-caches mean 145 s with a 3872 s outlier.
- Without claude-code-tmp the median run is 185 s, but 52 of 168 runs are still over 900 s,
  driven by host load on `nix-store-gc`, `zr-merged-worktrees` and `library-caches`.

The tool never overlaps itself (a lock) and launchd skips a tick while the job runs, so a slow
run only delays the next one; nothing breaks when a run outlasts the interval.

## Decision

1. The 900 s interval is a cadence, not a duration contract. It stays at 900 s and its option
   description says so. A run longer than the interval is expected under load.
2. The scratch-root idle sweeps (claude-code-tmp, build-tmp) get a 300 s time box in the
   scheduled run (`auto.sweepBudgetSeconds`, exported as `PGDR_TMP_SWEEP_BUDGET_SECONDS`),
   down from the library default of 1200 s. The sweep already resumes from a cursor, so one
   walk is spread over more runs (the walk takes about 700 s, so about three runs) and no
   deletion rule changes. The daily sweep keeps the library default.
3. The per-item 1800 s limit is unchanged.

Replaying the log with claude-code-tmp capped at 300 s gives a median run of 485 s (from
1128 s); 57 of 168 runs would still exceed 900 s (from 90), all of them load-driven tails.

## Consequences

- A normal-day run (the median) finishes inside the interval; a loaded-host tail still exceeds
  it, by design.
- Scratch trees are fully re-walked about every third run instead of every run; disk freed per
  walk is unchanged.
- Not changed, and a candidate for follow-up: `nix-store-gc` failing at the 1800 s limit under
  load, and `zr-merged-worktrees` taking up to 2132 s. Speeding those up needs their own
  investigation.
