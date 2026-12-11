# pg-router rejected level answers (by reason)

## What it means

pg-router rejected a level answer in the last 15 minutes.

pg_router_level_events_rejected_total increased over the last 15 minutes for the reason in this alert's reason label (unknown_resource, unknown_level, malformed, not_registered_sensor, future_observed_at, older_than_held, conflict).

## Where to check

- A sensor or a push sender is answering with something the router does not accept; check the router log for level_event_rejected.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
