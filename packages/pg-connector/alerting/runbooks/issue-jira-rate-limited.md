# pg-connector-issue-jira rate limited

## What it means

`pg-conn-issue-jira-rate-limited` (warning): Jira answered HTTP 429 to pg-connector-issue-jira more than twice in the last 10 minutes, sustained for 5 minutes, so Jira panels and attention data are going stale. Something is polling Jira too often (pg-router, pg-desk or SwiftBar). Inspect the events with {service_name="pg-connector-issue-jira"} | json | failure_class="rate_limited" and read op and error.

## Where to check

- The one-shot backend's events are the Loki stream `{service_name="pg-connector-issue-jira"}`; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-jira/loki-rules.yaml`.

## Possible causes

- Something polls Jira too often (pg-router, pg-desk or SwiftBar).

## Resolution

Read `op` and `error` of the 429 events and slow the polling caller.
