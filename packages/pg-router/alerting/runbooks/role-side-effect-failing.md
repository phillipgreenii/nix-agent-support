# pg-router role side-effect call failing with no success (by role, site and callee)

## What it means

a command role's side-effect call has failed repeatedly with no success.

pg_router_role_side_effect_calls_total shows three or more calls with a reason other than ok in the last hour, and none with reason ok, for the role, site and callee named by this alert's labels, for 30 minutes.

## Where to check

- The role's payload reported them in its calls trailer: look at the reason label to see why the call failed (not_found means the callee binary could not be found on the payload's PATH), then at the role's recent dispatch rows in the router's events.jsonl.

## Possible causes

- The alert does not fire while the router is paused.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding.
