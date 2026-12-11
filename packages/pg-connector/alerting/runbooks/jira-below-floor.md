# pg-connector-issue-jira origin budget is below its floor

## What it means

`pg-conn-jira-below-floor` (warning): pg_connector_issue_jira_origin_headroom (Jira's X-RateLimit-Remaining minus the daemon's rate_reserve_requests floor, 20 by default) averaged below 0 over 10 minutes and stayed there for 5 minutes: other traffic on the shared tenant is using most of its burst allowance, so the governor refuses requests below the floor and callers read stale rows. Read origin_remaining, origin_limit and origin_near_limit, the status op's rate_limit block, and events.jsonl (remaining on each origin row); reduce other Jira polling or lower rate_reserve_requests only with that evidence.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-issue-jira-daemon/` holds `events.jsonl`, `daemon.log.jsonl` and `client.log.jsonl`; the dashboard `pg-connector-issue-jira` shows the `pg_connector_issue_jira_*` series; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/jira-daemon/rules.yaml`.

## Possible causes

- Other traffic on the shared tenant uses most of the burst allowance.
- The `rate_reserve_requests` floor is higher than the tenant's allowance.

## Resolution

Read `origin_remaining`, `origin_limit` and the status op's rate limit block; reduce other Jira traffic or lower the floor.
