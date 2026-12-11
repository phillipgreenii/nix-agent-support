# pg-router resource below best for 6 hours (by resource)

## What it means

a pg-router resource has been below its best level for over 6 hours.

pg_router_resource_level has stayed above 0 for over 6 hours for the resource in this alert's resource label, whether or not a registration is blocked by it.

## Where to check

- Inspect it with pg-router level list.

## Possible causes

- A graded scale's level 1 is normal on some resources; compare pg_router_resource_scale_size and tune the threshold if this is the resting state.
- Monitor-only resources (no role requires them) are excluded in the rule's expression and never fire this alert.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (15m) has passed.
