# pg-connector-thread-slack authentication failing

## What it means

`pg-conn-thread-slack-auth-failing` (error): pg-connector-thread-slack saw an authentication failure from claude -p at least once in the last 15 minutes, so every Slack thread panel it feeds is empty or stale. Run `claude` interactively and check `/login` and `/mcp` (the Slack server may need re-authentication). Inspect the events with {service_name="pg-connector-thread-slack"} | json | failure_class="auth" and read the error field.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-thread-slack"}`; `claude` runs headless for each poll.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/thread-slack/loki-rules.yaml`.

## Possible causes

- `claude -p` is logged out or the Slack MCP server needs re-authentication.

## Resolution

Run `claude` interactively and check `/login` and `/mcp`.
