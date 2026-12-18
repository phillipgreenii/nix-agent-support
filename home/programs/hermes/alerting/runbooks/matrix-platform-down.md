# Hermes Matrix channel down

## What it means

`hermes-matrix-platform-down` (warning): `hermes_platform_up{hermes_platform="matrix"}` has been 0, or has gone missing while the gateway reports up and the host is awake, for over 10 minutes. The Matrix adapter failed to connect at startup or never started.

## Where to check

- Run `hermes-matrix-init --status` as the operator to see which of the token, device and room is wrong.
- Read `errors.log` and `agent.log` under `HERMES_HOME/logs`.
- The rule is in `home/programs/hermes/alerting/matrix-rules.yaml`.

## Possible causes

- A startup auth failure: the bot token is rejected.
- A missing token file or room, so the gateway came up without Matrix.
- Conduit is not answering.

## Not caused by

A dead gateway (`hermes-gateway-down` owns that: this rule stays quiet while the gateway gauge is not 1) or a sleeping host (the rule is gated on Prometheus's own self-scrape).

## Resolution

Fix the broken piece with `hermes-matrix-init`, then restart the gateway with `launchctl kickstart -k gui/$UID/com.phillipg.hermes-gateway`. The alert resolves when the platform gauge reports 1.
