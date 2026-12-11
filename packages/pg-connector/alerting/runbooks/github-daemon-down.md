# pg-connector-github daemon is down

## What it means

`pg-conn-github-daemon-down` (critical): pg_connector_github_daemon_up has reported 0, or gone missing from Prometheus entirely, for over 2 minutes while the host was awake: the daemon is not running or is not exporting. A sleeping host is deliberately not counted. Every pg-connector pr/ci call is answered unavailable meanwhile. Check the launchd entry for pg-connector-github and read daemon.log.jsonl in its state directory.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/rules.yaml`.

## Possible causes

- The daemon crashed or was stopped and launchd has not restarted it.
- The daemon runs but its OpenTelemetry export is failing, so the gauge is missing.
- The launch agent is not loaded for this user.

## Resolution

Check the launch agent with `launchctl list` for pg-connector-github and restart it; read `daemon.log.jsonl` for the exit cause.
