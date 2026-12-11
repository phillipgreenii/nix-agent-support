# pg-connector-github change settle is failing

## What it means

`pg-conn-github-settle-failing` (warning): More than 20 percent of pg_connector_github_change_settle increases over 30 minutes had a result other than settled (failed or timeout), with at least 3 non-settled results, while the host stayed awake for the whole window. A timed-out settle still appends its change row, and the awaited groups are expired when the change is detected whatever the settle result, so consumers' reads may go back to origin until the groups refresh. Check GitHub reachability, gh auth, the budget pause state and daemon.log.jsonl.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- GitHub or the network is unreachable, or `gh` auth failed.
- A budget pause stops settle checks from completing.

## Resolution

Fix reachability or auth; consumers' reads return to origin until the groups refresh.
