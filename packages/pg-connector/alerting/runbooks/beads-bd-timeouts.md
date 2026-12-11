# pg-connector-issue-beads bd calls timing out

## What it means

`pg-conn-beads-bd-timeouts` (warning): At least 5 calls of the beads backend in the last 15 minutes, sustained for 5 minutes, had a bd execution killed by the call deadline. The bd budget limits concurrency, so the dolt server itself is probably saturated or wedged. Inspect the events with {service_name="pg-connector-issue-beads"} | json | bd_timeouts > 0 and read op, bd_slowest_argv and bd_slowest_ms.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-issue-beads"}`; `bd` and the Dolt server answer from the host.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-beads/loki-rules.yaml`.

## Possible causes

- The Dolt server is saturated or wedged, so `bd` runs hit the call deadline.

## Resolution

Read `op`, `bd_slowest_argv` and `bd_slowest_ms` of the events and check the Dolt server.
