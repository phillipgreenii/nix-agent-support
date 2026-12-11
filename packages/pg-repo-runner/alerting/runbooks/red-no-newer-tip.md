# pg-repo-runner repo is red with no newer tip

## What it means

`pg_repo_runner_check_latest_red` has been 1 for over 24 hours: the latest check verdict of the primary tip is red and no newer tip replaced it (`pg-repo-runner-red-no-newer-tip`, warning).

## Where to check

- The verdict log under the runner's state directory.
- `pg-repo-runner status`.

## Possible causes

- A real failure in the repo's checks that nobody fixed.
- A flaky check that keeps failing on the same tip.

## Resolution

Read the verdict's log, fix the failure and push a new tip. The alert clears when a newer tip is verdicted or the verdict turns green.
