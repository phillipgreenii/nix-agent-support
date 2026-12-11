# pg-connector-github configured query is stale

## What it means

`pg-conn-github-query-stale` (warning): query_last_success_age_seconds for at least one configured query has been above 240 seconds (2 x the largest default query_ttl, 120 s) for over 10 minutes: its refreshes keep failing or are starved, so callers read stale rows. The query label names it. Check budget pauses (pg_connector_github_governor_paused), auth, and daemon.log.jsonl.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- Refreshes keep failing (auth, network, GitHub errors).
- The budget governor is paused, so refreshes are starved.
- A configured query's `query_ttl` is larger than the 240 second literal of the rule.

## Resolution

Find the failing query in the `query` label, read the daemon log for its errors, and wait out or fix the budget pause.
