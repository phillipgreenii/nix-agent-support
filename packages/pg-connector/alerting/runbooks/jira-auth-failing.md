# pg-connector-issue-jira daemon authentication failing

## What it means

`pg-conn-jira-auth-failing` (error): The pg-connector-issue-jira daemon saw an authentication failure (a 401/403 from Jira, error_code unauthenticated) at least once in the last 15 minutes, so every Jira panel it feeds is empty or stale. Rotate the zr-jira keychain item, then restart the daemon. Inspect the events with {service_name="pg-connector-issue-jira-daemon"} | json | failure_class="auth" and read error.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/loki-rules.yaml`.

## Possible causes

- The `zr-jira` token expired or was revoked.

## Resolution

Rotate the `zr-jira` keychain item, then restart the daemon.
