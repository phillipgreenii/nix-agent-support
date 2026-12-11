# pg-repo-runner checks keep hitting the wall-clock cap

## What it means

`pg_repo_runner_check_timeouts` rose by 2 or more in the last day for a repo: its verify checks were killed at `thresholds.check_timeout` (default 3600 s) and stored as red verdicts marked timedOut (`pg-repo-runner-check-timeouts`, warning).

## Where to check

- The check log under the runner's state directory for the last output.
- Running nix builds and the nix daemon.

## Possible causes

- A hung or stuck builder.
- A wedged nix daemon.
- A check that is legitimately slower than the cap.

## Resolution

Kill the stuck build and restart the nix daemon if needed; raise `thresholds.check_timeout` only if the check is legitimately slower. The alert clears when no new timeout is recorded for a day.
