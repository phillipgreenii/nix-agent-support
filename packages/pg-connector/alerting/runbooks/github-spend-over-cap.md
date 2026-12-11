# pg-connector-github GraphQL spend above the hourly cap

## What it means

`pg-conn-github-spend-over-cap` (warning): The daemon's GraphQL spend over the trailing hour is above 4000 points, the cutover value of graphql_points_per_hour. See pg_connector_github_budget_spent by purpose and group for what is spending it; the governor should be pausing refreshes at the cap, so a sustained breach means the cap is not holding or the configured cap is lower than this rule's literal.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- Refreshes or fills spend more than the cap allows.
- The governor cap is lower than the literal 4000 of the rule, or is not holding.

## Resolution

Read `pg_connector_github_budget_spent` by purpose and group, find the spender, and fix the cap or the query load.
