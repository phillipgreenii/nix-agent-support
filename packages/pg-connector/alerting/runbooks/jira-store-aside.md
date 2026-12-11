# pg-connector-issue-jira store moved aside or refused

## What it means

`pg-conn-jira-store-aside` (error): The daemon logged store_moved_aside or store_refused in the last 10 minutes: its store was corrupt or unmigratable and was moved aside and recreated (the cache is rebuilt from scratch), or the store schema is newer than this binary (a downgrade) and the daemon refused to start. Inspect the lines with {service_name="pg-connector-issue-jira-daemon"} | json | change=~"store_moved_aside|store_refused" and read the cause, found_version and supported_version fields.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/loki-rules.yaml`.

## Possible causes

- The store was corrupt or unmigratable and was moved aside and recreated.
- The store schema is newer than the binary (a downgrade) and the daemon refused to start.

## Resolution

Read `cause`, `found_version` and `supported_version` in the event. After a move-aside the cache rebuilds by itself; after a refusal upgrade the binary or move the store away.
