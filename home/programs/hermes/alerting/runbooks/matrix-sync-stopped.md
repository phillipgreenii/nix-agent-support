# Hermes Matrix bot stopped listening

## What it means

`hermes-matrix-sync-stopped` (critical): Hermes logged `Matrix: permanent auth error, stopping sync` in its `errors.log` in the last hour. The adapter's sync loop has ended, so Hermes reads no Matrix message until the gateway restarts, while the platform may still report up.

## Where to check

- Inspect the line with `{service_name="hermes-errors"} |= "Matrix: permanent auth error"` in Loki, or read `errors.log` under `HERMES_HOME/logs`; the exception names `M_UNKNOWN_TOKEN` or `M_FORBIDDEN`.
- Run `hermes-matrix-init --check` as the operator.
- The rule is in `home/programs/hermes/alerting/matrix-loki-rules.yaml`.

## Possible causes

- The bot's access token was rejected or revoked (`M_UNKNOWN_TOKEN`).
- The bot account was banned or lost its room membership (`M_FORBIDDEN`).

## Resolution

Run `hermes-matrix-init` as the operator to mint a fresh token, then restart the gateway with `launchctl kickstart -k gui/$UID/com.phillipg.hermes-gateway`. The line is written once and the loop never restarts by itself, so the alert stays up for the 1 hour window after the fix.
