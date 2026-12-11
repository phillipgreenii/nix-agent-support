# pg-connector-issue-jira authentication failing

## What it means

`pg-conn-issue-jira-auth-failing` (error): pg-connector-issue-jira saw an authentication failure (a 401/403 from Jira, or `pjira auth-status` not OK) at least once in the last 15 minutes, so every Jira panel it feeds is empty or stale. Run `pjira auth-status` and refresh the API token in pjira's secret source. Inspect the events with {service_name="pg-connector-issue-jira"} | json | failure_class="auth" and read error or auth_state.

## Where to check

- The one-shot backend's events are the Loki stream `{service_name="pg-connector-issue-jira"}`; `pjira auth-status` checks the credential.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-jira/loki-rules.yaml`.

## Possible causes

- A 401 or 403 from Jira: the API token expired or was revoked.
- `pjira auth-status` is not OK.

## Resolution

Run `pjira auth-status` and refresh the API token in `pjira`'s secret source.
