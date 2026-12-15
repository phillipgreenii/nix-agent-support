# pg-connector-issue-beads bd write killed at the call deadline

## What it means

`pg-conn-beads-write-timeout` (warning): At least one write call of the beads backend (op create, update, close, comment or transition) in the last 15 minutes had a bd execution killed by the call deadline. Unlike a killed read, which the next tick retries harmlessly, a killed write may or may not have reached the Dolt server, so the bead may be in an unknown state. Inspect the events with {service_name="pg-connector-issue-beads"} | json | bd_timeouts > 0 | op =~ "create|update|close|comment|transition" and read op, bd_slowest_argv and bd_slowest_ms.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-issue-beads"}`; `bd` and the Dolt server answer from the host.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-beads/loki-rules.yaml`.

## Possible causes

- The host is overloaded and the Dolt server (127.0.0.1:25252) answered the write slower than the call deadline.
- The Dolt server is saturated or wedged.

## Resolution

Read `op` and `bd_slowest_argv` of the event to find the bead the write targeted, run `bd show` on it, and repeat the write if it did not land. Check host load and the Dolt server.
