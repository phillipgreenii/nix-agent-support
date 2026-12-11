# pg-connector-github watches no PR while anchors are open

## What it means

`pg-conn-github-no-watched-prs` (warning): pg_connector_github_watched_entities has been 0 for over 30 minutes while pg_desk_pr_open_anchors (PRs that have an open anchor) is above 0: the marking step has not watched any of them, so their changes are not tracked. Run `pg-connector pr inspect <id>...` over the open-anchor PRs (its counts line reports how many are watched), then rerun the marking step. Suppressed while a pg-router router pause is active.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- The marking step has not run, so no PR is watched.
- The marking step ran but failed.

## Resolution

Run `pg-connector pr inspect <id>...` over the open-anchor PRs and rerun the marking step.
