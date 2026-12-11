# pg-connector-issue-jira daemon is down

## What it means

`pg-conn-jira-daemon-down` (error): pg_connector_issue_jira_daemon_up has reported 0, or gone missing from Prometheus entirely, for over 2 minutes while the host was awake: the daemon is not running or is not exporting. A sleeping host is deliberately not counted. Every pg-connector Jira call is answered unavailable meanwhile. Check the launchd entry for the daemon and read daemon.log.jsonl in its state directory.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- The daemon crashed or was stopped and launchd has not restarted it.
- The daemon runs but its OpenTelemetry export is failing.
- The launch agent is not loaded for this user.

## Resolution

Check the launch agent for the Jira daemon and restart it; read `daemon.log.jsonl` for the exit cause.
