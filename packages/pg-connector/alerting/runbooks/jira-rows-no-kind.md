# pg-connector-issue-jira change rows without a kind

## What it means

`pg-conn-jira-rows-no-kind` (warning): pg_connector_issue_jira_change_rows_without_kind is above 0 for over 2 minutes: the change detector wrote rows that carry no kind, so consumers cannot route them. Any non-zero value is a defect; read daemon.log.jsonl and the change feed rows.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- A change detector defect writes rows without a kind.

## Resolution

Any non-zero value is a defect: read `daemon.log.jsonl` and the change feed rows and fix the detector.
