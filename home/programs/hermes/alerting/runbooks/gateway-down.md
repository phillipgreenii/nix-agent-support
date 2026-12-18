# Hermes gateway down

## What it means

`hermes-gateway-down` (critical): `hermes_gateway_up` (OTLP gauge `hermes.gateway.up`) has been 0, or has gone missing while the host is awake, for over 5 minutes. The gateway process is down, wedged or cannot reach the local collector.

## Where to check

- `launchctl list com.phillipg.hermes-gateway` shows whether the launchd job has a PID and its last exit status.
- The launchd logs sit in the `hermes-launchd` directory of the state directory; the gateway's own logs are `agent.log` and `errors.log` under `HERMES_HOME/logs`.
- The rule is in `home/programs/hermes/alerting/rules.yaml`.

## Possible causes

- The gateway failed at startup (a bad config, a missing credential) and the agent keeps restarting it.
- The process is wedged and no longer exports its health gauges.
- The OTLP path to the local collector is broken, so the gauge never arrives although the gateway runs.

## Not caused by

A sleeping host: the rule is gated on Prometheus's own self-scrape, so a sleep or a DarkWake leaves it quiet.

## Resolution

Read the last lines of the launchd log and `errors.log`, fix the startup failure, then restart the gateway as the operator with `launchctl kickstart -k gui/$UID/com.phillipg.hermes-gateway`. The alert resolves when `hermes_gateway_up` reports 1 again.
