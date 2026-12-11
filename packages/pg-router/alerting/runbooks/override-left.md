# pg-router operator override left in place (by resource)

## What it means

a pg-router operator override with a lease has been in force for over 12 hours.

pg_router_resource_level_override_active has been 1 for over 12 hours for the resource in this alert's resource label, on an override that has a lease.

## Where to check

- `pg-router status` and the router log for the condition named above.

## Possible causes

- Remove it with pg-router level clear <resource> if the reason has passed.
- An until-cleared override has no lease and is not reported here.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (15m) has passed.
