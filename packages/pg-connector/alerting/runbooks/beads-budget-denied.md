# pg-connector-issue-beads bd budget denying calls

## What it means

`pg-conn-beads-budget-denied` (warning): The beads backend answered unavailable (retryable) to at least 5 calls in the last 15 minutes, sustained for 5 minutes, because no bd slot or per-minute window entry was free within the wait bound. Callers poll beads faster than the bd budget admits. Inspect the events with {service_name="pg-connector-issue-beads"} | json | budget_denied > 0 and read op and budget_wait_ms. A sustained rate is the signal that would justify a beads daemon.

## Where to check

- The backend's events are the Loki stream `{service_name="pg-connector-issue-beads"}`; `bd` and the Dolt server answer from the host.
- The fired alert's labels name the series; the rule is in `packages/pg-connector/alerting/issue-beads/loki-rules.yaml`.

## Possible causes

- Callers poll beads faster than the `bd` budget admits.
- A slow `bd` call holds the slots.

## Resolution

Read `op` and `budget_wait_ms` of the events and slow the caller; a sustained rate would justify a beads daemon.
