# pg-router role has been paused for 4 hours (by role)

## What it means

a pg-router role has been paused for over 4 hours.

pg_router_role_paused has been 1 for over 4 hours for the role in this alert's role label: its requirements fail, or the operator paused the router.

## Where to check

- Inspect it with pg-router explain <role> and pg-router level list; resume an operator pause with pg-router resume.

## Possible causes

- The condition above held for the rule's `for` window; the first check names the usual cause.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (15m) has passed.
