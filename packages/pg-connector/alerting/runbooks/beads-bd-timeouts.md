# pg-connector-issue-beads bd calls timing out

## What it means

`pg-conn-beads-bd-timeouts` (warning): More than 5% of the bd-backed calls of the beads backend in the last hour (at least 200 calls, so more than 10 killed calls), sustained for 30 minutes, had a bd execution killed by the call deadline. A short burst of host load kills a few reads that the next tick retries and does not fire this rule; a sustained share means the dolt server itself is saturated or wedged. Inspect the events with {service_name="pg-connector-issue-beads"} | json | bd_timeouts > 0 and read op, bd_slowest_argv and bd_slowest_ms. A killed write fires `pg-conn-beads-write-timeout` on its own.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-issue-beads"}`; `bd` and the Dolt server answer from the host.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-beads/loki-rules.yaml`.

## Possible causes

- The Dolt server is saturated or wedged, so `bd` runs hit the call deadline.
- Sustained host overload slows the Dolt server (127.0.0.1:25252) for longer than a burst.

## Resolution

Read `op`, `bd_slowest_argv` and `bd_slowest_ms` of the events and check host load and the Dolt server.
