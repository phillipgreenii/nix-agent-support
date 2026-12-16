# pg-gwm reaps of a repository keep ending without completing

## What it means

`pg_gwm_reap_incomplete_runs` is 12 or more for a repository (`pg-gwm-reap-not-completing`, warning). The value is the number of consecutive reaper runs of that repository whose outcome was `deadline`, `error` or `unreachable`. A run that ended `completed` resets it to 0, a run that was `skipped` (another reap held the repository) neither counts nor resets, and a run counts once however many times its entry is written. The count lives in `reaper.json` under `~/.local/state/pg-gwm/`, one value per repository.

`pg-gwm-reaper-stale` cannot see this failure: it fires when no run finished without an error for over 30 minutes, and a run that ends at its deadline still made progress. A repository whose every reap ends at the deadline, while the others finish, stays invisible to it.

## Where to check

- The repository's warnings in the reaper log: `jq -c '.results[] | select(.repo | endswith("<repo name>")) | {outcome, started, warnings}' ~/.local/state/pg-gwm-reaper/reap.jsonl | tail`.
- What a run would do now: `pg-gwm reap --dry-run` in the repository (read-only).
- What the repository holds: `pg-gwm list` in the repository, looking for `broken`, `reclaiming` and `creating` worktrees that do not move between runs.

## Possible causes

- A lock the sweep must leave alone: a live git holds an `index.lock` or a worktree lock, so the reclaim or the unsaved-work check is retried on every run (warnings name `index.lock` or "git was too slow to check worktree").
- A standby create that outlasts the deadline: warnings read "standby create ... stopped at the reap deadline" every run.
- A slow host or a very large repository: `git status` times out on every run (warnings read "git timed out after 2m0s"), so the reclaim of the same worktree is left for the next run.
- An unmounted volume: the repository counts as unreachable on every run, and the count reaches the threshold on purpose (operator ruling, Phillip, 2026-12-15: "just fail on an unmounted repo. that isn't a usecase i expect to ever see.").

## Not caused by

A sleeping host: the count grows only when a run happens, never with elapsed time, and the rule reads the series through a 30 minute window with no reference to the host's clock.

## Resolution

Fix what the warnings name (a stuck lock, a repository too slow for the deadline, a volume that is not mounted), then let the next reap run. The first run that ends `completed` sets the count to 0 and the alert clears.

## Threshold

The threshold is 12 consecutive runs. It was checked by replaying `~/.local/state/pg-gwm-reaper/reap.jsonl` (2900 run records, 2026-11 to 2026-12-15) with the counter's own rule: `deadline`, `error` and `unreachable` runs add one, `completed` resets, `skipped` passes without breaking a streak.

| Repository              | Runs        | Longest streak | Streaks of 12 or more | Streaks of 8 to 11 |
| ----------------------- | ----------- | -------------- | --------------------- | ------------------ |
| the affected repository | 2895        | 32             | 8                     | 4                  |
| every other repository  | 787 to 2629 | 2              | 0                     | 0                  |

The eight streaks of 12 or more all fall in the incident and each was a defect of pg-gwm itself, not a healthy repository:

| Streak (runs) | Started (UTC)       | Dominant warnings                                                                    | Fixed by                                                                                                          |
| ------------- | ------------------- | ------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------- |
| 14            | 2026-12-02          | `git status` timed out after 2m0s; removal outlasted the item timeout                | 2026-12-03 bound on the retry step and cleanup of half-removed worktrees; 2026-12-09 bound on the reclaim removal |
| 26            | 2026-12-08 to 12-09 | retry step used its share of the deadline; status timeouts                           | 2026-12-09 reclaim bounded by the deadline; standby create retried instead of marked broken                       |
| 32            | 2026-12-09 to 12-10 | same, plus reclaims left to the next reap                                            | 2026-12-09 reclaim retried on a held git lock; 2026-12-10 reused worktree declined on a held lock                 |
| 13            | 2026-12-10          | removals past the retry step's share; status timeouts                                | 2026-12-10 held-lock decline; 2026-12-11 stale `index.lock` swept before preserve                                 |
| 12            | 2026-12-11          | status timeouts; standby create stopped at the deadline                              | 2026-12-11 stale `index.lock` sweep; 2026-12-12 private hook bundle removed on release                            |
| 23            | 2026-12-14 to 12-15 | git too slow to check a worktree; reclaim past the deadline                          | 2026-12-15 removal by rename-aside and rotated retry order                                                        |
| 16            | 2026-12-15          | same, plus `context deadline exceeded`                                               | 2026-12-15 preservation runs no hooks; worktree locks of a killed git removed                                     |
| 15            | 2026-12-15          | `git add -A` refused by a stale `index.lock`; standby create stopped at the deadline | 2026-12-15 stale `index.lock` swept before every unsaved-work check                                               |

The four streaks of 8 to 11 (lengths 10, 9, 9 and 8, on 2026-12-03, 12-07, 12-08 and 12-11) carry the same warnings and were defects too. None was a healthy repository, so the threshold of 12 raises no false alarm; a lower threshold between 3 and 8 would have flagged them sooner at no cost in false alarms on this data. 12 is kept because the alert text, the invariant and the rule pin it; moving it is an operator decision.

In time: the reaper starts every 600 seconds and a run on the affected repository took up to about 14 minutes in the incident, so consecutive runs started 10 to 27 minutes apart (the streaks of 12, 13 and 14 spanned 4 h 08 min, 4 h 57 min and 5 h 56 min from first to last start). Twelve runs is roughly 3 to 5 hours of stall before the alert fires.
