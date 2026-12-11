# pg-connector-thread-slack unavailable

## What it means

`pg-conn-thread-slack-unavailable` (warning): pg-connector-thread-slack answered unavailable (not counting authentication failures) 3 or more times within the last 90 minutes. It is polled about every 30 minutes, so that is roughly three failing polls in a row -- claude is missing or failing, the Slack MCP is not configured or not answering, a spend limit was hit, or the model is not returning the requested JSON. A single failed poll does not alert; the alert clears within 90 minutes of the last failure. Inspect the events with {service_name="pg-connector-thread-slack"} | json | error_code="unavailable" and read failure_stage and error.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-thread-slack"}`; `claude` runs headless for each poll.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/thread-slack/loki-rules.yaml`.

## Possible causes

- `claude` is missing or failing.
- The Slack MCP is not configured or not answering.
- A spend limit was hit, or the model did not return the requested JSON.

## Resolution

Read the `error` field of the events; the alert clears within 90 minutes of the last failure.
