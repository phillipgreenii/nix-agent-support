# pg-connector-issue-jira daemon rate limited

## What it means

`pg-conn-jira-rate-limited` (warning): Jira answered HTTP 429 to the pg-connector-issue-jira daemon more than twice in the last 10 minutes, sustained for 5 minutes, so Jira panels and attention data are going stale. Something is polling Jira too often. Inspect the events with {service_name="pg-connector-issue-jira-daemon"} | json | failure_class="rate_limited" and read op, purpose and group.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/loki-rules.yaml`.

## Possible causes

- Something polls Jira too often.
- Other tenants of the shared Jira burst allowance use it up.

## Resolution

Read `op`, `purpose` and `group` of the 429 events and slow the polling caller.
