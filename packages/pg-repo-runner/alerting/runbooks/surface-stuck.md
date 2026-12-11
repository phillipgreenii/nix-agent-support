# pg-repo-runner failure surfacing is stuck

## What it means

`pg_repo_runner_surface_open` (labels `repo` and `kind`: red, diverged, needs-relock, build-red) has been 1 for over 7 days: the surfaced item for the repo has not been resolved (`pg-repo-runner-surface-stuck`, warning).

## Where to check

- `pg-repo-runner status` for the open items.
- The tracker for the item of that kind.

## Possible causes

- The surfaced item is open and nobody worked it.
- The cause was fixed but the item was never closed.

## Resolution

Find the open item for the kind, fix the cause or close the item if it is stale. The alert clears when the gauge drops to 0.
