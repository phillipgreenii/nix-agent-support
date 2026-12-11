# pg-connector-issue-jira unavailable

## What it means

`pg-conn-issue-jira-unavailable` (warning): pg-connector-issue-jira has answered unavailable (not counting throttling) in every 5 minute window for over 10 minutes -- pjira is missing or failing, or Jira is unreachable or answering 5xx. Inspect the events with {service_name="pg-connector-issue-jira"} | json | error_code="unavailable" and read error.

## Where to check

- The one-shot backend's events are the Loki stream `{service_name="pg-connector-issue-jira"}`; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-jira/loki-rules.yaml`.

## Possible causes

- `pjira` is missing or failing.
- Jira is unreachable or answering 5xx.

## Resolution

Check `pjira` on the host and Jira's status; read the `error` field of the events.
