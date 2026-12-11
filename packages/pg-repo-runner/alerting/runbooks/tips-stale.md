# pg-repo-runner has not run for a repo

## What it means

More than 30 minutes have passed since `pg_repo_runner_tips_last_run_timestamp_seconds` for a repo, while the host is awake, pg-router is not in load backoff and admits the poll (`pg-repo-runner-tips-stale`, error).

## Where to check

- `pg-router status --json` for the daemon and `pg-router level list` / `pg-router explain` for a held resource.
- The runner's run log under `~/.local/state/pg-repo-runner/`.

## Possible causes

- The pg-router daemon is stopped or wedged.
- The `repo-tip-source-<repo>` registration is missing from the router.
- The tips run hangs before it emits its gauges.

## Resolution

Restart the pg-router daemon if it is down, then run `pg-repo-runner tips --repo <repo>` by hand and fix what the log names. The alert clears when the gauge advances.
