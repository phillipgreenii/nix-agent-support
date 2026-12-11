# pg-connector-issue-jira daemon unavailable

## What it means

`pg-conn-jira-unavailable` (warning): The pg-connector-issue-jira daemon has answered unavailable (not counting throttling) in every 5 minute window for over 10 minutes -- pjira is missing or failing, or Jira is unreachable or answering 5xx. Inspect the events with {service_name="pg-connector-issue-jira-daemon"} | json | error_code="unavailable" and read error.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/loki-rules.yaml`.

## Possible causes

- `pjira` is missing or failing.
- Jira is unreachable or answering 5xx.

## Resolution

Check `pjira` on the host and Jira's status; read the `error` field of the events.
