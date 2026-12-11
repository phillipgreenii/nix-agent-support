# pg-connector-issue-jira tracked set is over its size

## What it means

`pg-conn-jira-tracked-over` (warning): The daemon tracks more than 55 entities across all classes (its configured tracked_set_alert_size) for over 10 minutes, so the set it keeps fresh is larger than the size it was configured and measured for and refreshes cost more Jira calls than planned. See pg_connector_issue_jira_tracked_entities by class for which class is growing.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- The watched union of issues grew past the configured `tracked_set_alert_size`.
- The configured size is lower than the measured union.

## Resolution

Find the growing class in `pg_connector_issue_jira_tracked_entities`, trim watched queries or raise `tracked_set_alert_size`.
