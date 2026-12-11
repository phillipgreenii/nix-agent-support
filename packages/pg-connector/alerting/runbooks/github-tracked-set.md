# pg-connector-github tracked set or governor backlog is growing

## What it means

`pg-conn-github-tracked-set` (warning): For over 30 minutes at least one of: the tracked set (pg_connector_github_tracked_entities, classes members and other_open) is above 0.8 of pg_connector_github_tracked_limit; it grew by more than 0.1 of the limit in a day while above 0.5 of it; or pg_connector_github_governor_backlog (queued tasks due now that have not gone out) summed over the classes is above 500. The limit caps and evicts nothing, so a breach means keep-alive refreshes will outgrow the budget. Compare the members and other_open series (`pg-connector pr inspect <id>...` answers tracked and watched for one PR), raise tracked_set_limit only after checking why the set grew, and read pg_connector_github_governor_paused for a budget pause. Suppressed while a pg-router router pause is active.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- The tracked set grew toward the configured limit.
- The governor backlog is above 500 tasks, so keep-alive refreshes outgrow the budget.

## Resolution

Compare the members and other-open classes, trim the watched queries or raise the limit and budget.
