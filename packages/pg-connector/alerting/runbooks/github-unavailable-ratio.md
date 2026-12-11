# pg-connector-github unavailable ratio high

## What it means

`pg-conn-github-unavailable-ratio` (warning): More than 5 percent of the requests the pg-connector-github daemon answered in the last hour (with at least 50 answered) failed with error_code unavailable: a per-op call budget is being exceeded (a killed gh or origin call, often under host load), or GitHub or the network is failing. The daemon baseline is about 0.3 percent. Inspect the failures with {service_name="pg-connector-github"} | json | kind="request" | error_code="unavailable" and read the op and error fields; check host load before raising a budget.

## Where to check

- The daemon's state directory `$XDG_STATE_HOME/pg-connector-github/` holds `daemon.log.jsonl`; the dashboard `pg-connector-github` shows the `pg_connector_github_*` series; `pg-connector pr inspect <id>` answers through the daemon.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/github/loki-rules.yaml`.

## Possible causes

- A per-op call budget is exceeded (a killed `gh` or origin call, often under host load).
- GitHub or the network is failing.

## Resolution

Read the failing `op` and `error` fields, check host load, and GitHub status.
