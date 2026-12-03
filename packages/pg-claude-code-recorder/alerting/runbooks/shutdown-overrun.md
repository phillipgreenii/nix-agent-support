# pg-claude-code-recorder shutdown overran its deadline

## What it means

The daemon logged `shutdown_overrun` in the last 24 hours: a stop did not finish before the deadline, so the daemon exited non-zero and the launch agent restarted it (`pg-ccrec-shutdown-overrun`, warning, evaluated by the Loki ruler).

## Where to check

- `{service_name="pg-claude-code-recorder"} | json | event="shutdown_overrun"`; the fields `phase`, `phase_elapsed_ms` and `in_flight` say where it was, and the `shutdown_phase` events before it name the slow steps.
- `pg-claude-code-recorder status`.

## Possible causes

- A shutdown step is stuck (a database close, a copy in flight).
- The host was under heavy load while stopping.

## Resolution

One event needs nothing. Repeated events mean a step of the shutdown is stuck: read the phase fields and report the step. The alert clears 24 hours after the last event.
