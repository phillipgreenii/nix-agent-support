# pg-origin-guard git authentication unavailable

## What it means

`pg-origin-guard-auth-unavailable` (critical): pg-origin-guard has reported git authentication to a realm as unavailable (its last `guard_state` event in the past 2 hours has `available=0`) for at least 10 minutes. The reason is in the `guard_state` event of the pg-origin-guard log.

## Where to check

- Run `pg-origin-guard status` and `pg-origin-guard check --realm <realm>` (the realm is a label on the alert) and read the reason.
- The events are the Loki stream `{service_name="pg-origin-guard"}`; inspect them with `{service_name="pg-origin-guard"} | json | event="guard_state"` and read `reason`.
- The rule is in `packages/pg-origin-guard/alerting/loki-rules.yaml`.

## Possible causes

- The realm's SSH certificate expired or could not be refreshed.
- The credential helper, the SSH agent or the network path to the realm is down.
- The guard's breaker is open after repeated failures and is waiting for a successful check.

## Resolution

Fix the cause named in the `reason` field (renew the certificate, restore the agent or network) and run `pg-origin-guard check --realm <realm>`; the alert resolves on the first evaluation after an `available=1` event. The tool writes events only when something runs it, so an outage with no caller resolves once the 2 hour window passes without recovery.
