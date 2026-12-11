# pg-repo-runner clone is diverged

## What it means

`pg_repo_runner_sync_diverged` has been 1 for over an hour: the clone has commits the remote lacks and the remote has commits the clone lacks (`pg-repo-runner-diverged`, warning).

## Where to check

- `git -C <clone> status` and `git log --oneline origin/<primary>..<primary>` in the clone.

## Possible causes

- A local commit on the primary branch that was never pushed while the remote moved.
- A force-push on the remote.

## Resolution

Use the reconcile-repo skill to rebase and resolve the clone. The alert clears after the next sync finds no divergence.
