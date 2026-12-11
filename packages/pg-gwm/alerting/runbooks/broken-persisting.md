# pg-gwm worktree stays broken

## What it means

`pg_gwm_broken_worktrees` has been above 0 for an hour for a repository (`pg-gwm-broken-persisting`, warning): a worktree is in the broken state and the reaper has not been able to remove it.

## Where to check

- `pg-gwm list`, then `pg-gwm info <id>` for the broken worktree.
- The event log under the repository git directory (`pg-gwm/events-*.jsonl`).

## Possible causes

- A removal that keeps failing (a locked or busy directory, a git error).
- A create stopped at the run deadline that the next run could not complete.

## Resolution

Fix the reason in the event log, then run `pg-gwm reap` to retry the removal. The alert holds for 15 minutes after the count returns to 0.
