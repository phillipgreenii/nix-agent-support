# Hermes Claude login lapsed

## What it means

`hermes-claude-login-lapsed` (critical): Hermes logged `ClaudeCodeLoggedOut` (the Claude Code login has no usable credentials) in its `errors.log` in the last 10 minutes, sustained for 2 minutes. Every Hermes turn fails while this lasts, so Hermes cannot tell the operator itself and no decision record is written.

## Where to check

- Inspect the lines with `{service_name="hermes-errors"} |~ "ClaudeCodeLoggedOut"` in Loki, or read `errors.log` under `HERMES_HOME/logs`.
- Run `claude auth status` as the user Hermes runs as, with the same `CLAUDE_CONFIG_DIR` the gateway agent is configured with.
- The rule is in `home/programs/hermes/alerting/loki-rules.yaml`.

## Possible causes

- The Claude login expired or was signed out.
- The gateway runs with a different `CLAUDE_CONFIG_DIR` than the one that was logged in.

## Resolution

Run `claude auth login` as the user Hermes runs as (with the same `CLAUDE_CONFIG_DIR`), then confirm with a message to Hermes. The alert resolves once no such line is logged for the 10 minute window.
