# pg-repo-runner tips run is failing for a repo

## What it means

The runner's \`pg_repo_runner_tips_ok\` gauge has been 0 for a repo for over 15 minutes: its \`tips\` run exits 1 for it (\`pg-repo-runner-tips-failing\`, error).

## Where to check

- `pg-repo-runner tips --repo <repo>` run by hand.
- The run log under the runner's state directory (`~/.local/state/pg-repo-runner/run.log`).

## Possible causes

- The repo's clone is missing or moved.
- The repo key is no longer in the workspace or the runner allow-list.
- A git or filesystem error while reading the tips.

## Resolution

Run `pg-repo-runner tips --repo <repo>` by hand, read the error, and restore the clone or the allow-list entry. The alert clears after the next successful tips run.
