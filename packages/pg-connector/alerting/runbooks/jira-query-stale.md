# pg-connector-issue-jira configured query is stale

## What it means

`pg-conn-jira-query-stale` (warning): query_last_success_age_seconds for at least one configured query has been above 1500 seconds (5 x the default query_ttl_default of 300 s, so a short throttle pause does not page) for over 5 minutes: its refreshes keep failing or are starved, so callers read stale rows. The query label names it. Check budget pauses (pg_connector_issue_jira_governor_paused), auth, and daemon.log.jsonl and events.jsonl.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- Refreshes keep failing (auth, Jira errors, throttling).
- The budget governor is paused, so refreshes are starved.

## Resolution

Find the failing query in the `query` label; read `daemon.log.jsonl` and `events.jsonl`; fix the pause cause.
