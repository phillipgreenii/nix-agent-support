# pg-connector-issue-jira change settle is holding

## What it means

`pg-conn-jira-settle-holding` (warning): The change settle pending gauge has stayed above 0 for a trailing 10 minutes, sustained for 5 minutes (the settle timeout is 30 s by default, so pending rows normally drain in well under a minute): rows are held and consumers' reads are going back to origin. Check Jira reachability, the budget pause state (pg_connector_issue_jira_governor_paused) and daemon.log.jsonl.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- Jira is unreachable or throttling, so settle checks do not complete.
- A budget pause holds the rows.

## Resolution

Fix Jira reachability or the pause; consumers' reads return to origin until the rows drain.
