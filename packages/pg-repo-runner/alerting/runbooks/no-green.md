# pg-repo-runner has no locked green check for a repo

## What it means

`pg_repo_runner_check_last_green_or_epoch_seconds` is older than 2 days for a repo and its primary tip is not locked green (`pg-repo-runner-no-green`, warning).

## Where to check

- The latest verdicts under the runner's state directory.
- `pg-repo-runner status`.

## Possible causes

- Every tip is red or superseded.
- Verify is declined by the load ceiling.
- Verify is disabled for the repo.

## Resolution

Fix the failing check or enable verify; the verify role is a signal, never a gate. The alert clears when a green verdict is locked or the tip itself is locked green.
